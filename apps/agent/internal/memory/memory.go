// Package memory stima quanta RAM possono arrivare a usare i servizi e i siti con
// le loro impostazioni, e la confronta con quella della macchina.
//
// Sono stime: servono a capire se si sta promettendo più RAM di quella che c'è,
// prima che il sistema chiuda un database. Dove l'uso reale è già più alto della
// stima vale quello.
package memory

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/sites"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

const mb = 1 << 20

type part struct {
	Label  string `json:"label"`
	Steady int64  `json:"steadyBytes"`
	Peak   int64  `json:"peakBytes"`
}

type item struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	App       string  `json:"app"`
	Series    string  `json:"series"`
	Domain    *string `json:"domain"`
	Running   bool    `json:"running"`
	Now       *int64  `json:"nowBytes"`
	Steady    int64   `json:"steadyBytes"`
	Peak      int64   `json:"peakBytes"`
	Parts     []part  `json:"parts"`
	Unlimited *string `json:"unlimited"`

	values map[string]string
	loads  []load
}

// load è un sito PHP con il limite di memoria che gli vale davvero.
type load struct {
	sites.Load
	limit float64 // MB per richiesta, 0 se è senza limite
}

type suggestion struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	App     string  `json:"app"`
	Series  string  `json:"series"`
	Domain  *string `json:"domain"`
	Key     string  `json:"key"`
	Label   string  `json:"label"`
	Current string  `json:"current"`
	Value   string  `json:"value"`
	Unit    string  `json:"unit"`
	Reason  string  `json:"reason"`
}

type result struct {
	Total       int64        `json:"totalBytes"`
	Available   int64        `json:"availableBytes"`
	Swap        int64        `json:"swapBytes"`
	Other       int64        `json:"otherBytes"`
	Reserve     int64        `json:"reserveBytes"`
	Now         int64        `json:"nowBytes"`
	Steady      int64        `json:"steadyBytes"`
	Peak        int64        `json:"peakBytes"`
	Level       string       `json:"level"`
	Items       []*item      `json:"items"`
	Suggestions []suggestion `json:"suggestions"`
}

// Estimate risponde anche "come sarebbe se": con app, series e values quelle
// impostazioni contano come già cambiate.
func Estimate(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	instances, err := stack.Instances()
	if err != nil {
		return nil, err
	}
	loads := sites.Loads()
	items := []*item{}
	for _, i := range instances {
		var changes map[string]string
		if app := payload.OptionalString("app"); app != nil && *app == i.App && payload["series"] == i.Series {
			changes = stack.Values(payload, "values")
		}
		found, err := itemsOf(i, changes, loads)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", i.Name, err)
		}
		items = append(items, found...)
	}
	info := system.ReadMemory()
	if stack.Simulated() {
		info = system.MemoryInfo{Total: 4 << 30, Available: 3 << 30}
	} else {
		measure(items, loads)
	}
	return summarize(items, info), nil
}

func itemsOf(i stack.Instance, changes map[string]string, all []sites.Load) ([]*item, error) {
	base := item{ID: i.ID, Name: i.Name, App: i.App, Series: i.Series, Parts: []part{},
		Running: i.ServiceState != nil && *i.ServiceState != "inactive"}
	own := []sites.Load{}
	for _, l := range all {
		if l.App == i.App && l.Series == i.Series {
			own = append(own, l)
		}
	}
	if i.App == "node" {
		out := []*item{}
		for _, l := range own {
			next := base
			next.ID, next.Name, next.Domain, next.Running = l.Domain, l.Domain, &l.Domain, true
			if limit := sites.MemoryLimitMB(l.MemoryLimit); limit != nil {
				peak := float64(*limit)
				next.add(stack.MemoryPart{Label: "limite dell'app", Steady: min(60, peak), Peak: peak})
			} else {
				next.add(stack.MemoryPart{Label: "app", Steady: 60, Peak: 60})
				next.unlimited("L'app non ha un limite di memoria: conta ciò che usa ora. Puoi darglielo dal sito, nella scheda App.")
			}
			out = append(out, &next)
		}
		return out, nil
	}
	values, err := i.SettingValues(changes)
	if err != nil {
		return nil, err
	}
	base.values = values
	switch i.App {
	case "php":
		base.add(stack.MemoryPart{Label: "programma", Steady: 12, Peak: 12})
		if len(own) > 0 {
			base.opcache(values)
		}
		for _, l := range own {
			base.site(l, values)
		}
		return []*item{&base}, nil
	case "lsphp", "frankenphp": // ogni sito ha il suo
		out := []*item{}
		for _, l := range own {
			next := base
			next.ID, next.Name, next.Domain, next.Running, next.Parts = l.Domain, l.Domain, &l.Domain, true, []part{}
			next.add(stack.MemoryPart{Label: "programma", Steady: 25, Peak: 25})
			next.opcache(values)
			next.site(l, values)
			out = append(out, &next)
		}
		return out, nil
	}
	for _, p := range i.MemoryParts(values) {
		base.add(p)
	}
	if i.App == "redis" && values["cache"] == "0" {
		base.unlimited("Senza una memoria massima può crescere finché c'è RAM: conta ciò che usa ora.")
	}
	return []*item{&base}, nil
}

func (it *item) add(p stack.MemoryPart) {
	next := part{p.Label, int64(p.Steady * mb), int64(p.Peak * mb)}
	if next.Peak == 0 {
		return
	}
	it.Parts = append(it.Parts, next)
	it.Steady += next.Steady
	it.Peak += next.Peak
}

func (it *item) unlimited(reason string) { it.Unlimited = &reason }

func (it *item) opcache(values map[string]string) {
	if values["opcacheEnabled"] == "off" {
		return
	}
	size := float(values["opcache"])
	it.add(stack.MemoryPart{Label: "script compilati (OPcache)", Steady: size, Peak: size})
}

// typicalRequest è quanto usa di solito una richiesta PHP, in MB.
const typicalRequest = 64

func (it *item) site(l sites.Load, values map[string]string) {
	limit := float(values["memory"]) // 0 se il php.ini dice -1
	if l.MemoryLimit != "" {
		limit = 0
		if own := sites.MemoryLimitMB(l.MemoryLimit); own != nil {
			limit = float64(*own)
		}
	}
	it.loads = append(it.loads, load{l, limit})
	label := fmt.Sprintf("%d richieste PHP da %.0f MB", l.Processes, limit)
	each := limit
	if limit == 0 {
		each = typicalRequest
		label = fmt.Sprintf("%d richieste PHP senza limite di memoria", l.Processes)
		it.unlimited("Una richiesta di " + l.Domain + " può usare tutta la RAM: memory_limit non ha un massimo.")
	}
	if it.Domain == nil { // PHP-FPM, in comune tra più siti
		label += " di " + l.Domain
	}
	it.add(stack.MemoryPart{Label: label, Steady: min(each, typicalRequest), Peak: each * float64(l.Processes)})
}

// measure aggiunge la RAM usata adesso.
func measure(items []*item, loads []sites.Load) {
	services, names := map[*item]string{}, []string{}
	for _, it := range items {
		if it.Domain == nil {
			if instance, err := stack.Installed(it.App, it.Series); err == nil && instance != nil {
				services[it] = instance.ServiceName()
			}
		} else if index := slices.IndexFunc(loads, func(l sites.Load) bool { return l.Domain == *it.Domain }); index >= 0 {
			services[it] = loads[index].Service
		}
		if services[it] != "" {
			names = append(names, services[it])
		}
	}
	used := stack.MemoryUse(names...)
	for it, name := range services {
		if bytes, ok := used[name]; ok {
			it.Now = &bytes
		}
	}
}

// reserve resta al sistema: senza un po' di spazio per i file rallenta tutto.
func reserve(total int64) int64 { return max(128*mb, total/20) }

func summarize(items []*item, info system.MemoryInfo) result {
	out := result{Total: info.Total, Available: info.Available, Swap: info.Swap, Reserve: reserve(info.Total), Items: items,
		Suggestions: []suggestion{}, Now: info.Total - info.Available}
	out.Other = out.Now
	for _, it := range items {
		if it.Now != nil {
			out.Other -= *it.Now
			it.Steady, it.Peak = max(it.Steady, *it.Now), max(it.Peak, *it.Now)
		}
		if !it.Running {
			continue
		}
		out.Steady += it.Steady
		out.Peak += it.Peak
	}
	out.Other = max(0, out.Other)
	out.Steady += out.Other
	out.Peak += out.Other
	usable := out.Total - out.Reserve
	switch {
	case out.Steady > usable:
		out.Level = "over"
	case out.Peak > usable:
		out.Level = "tight"
	default:
		out.Level = "ok"
	}
	out.suggest(usable)
	slices.SortStableFunc(out.Items, func(a, b *item) int { return cmp.Compare(b.Peak, a.Peak) })
	return out
}

func (it *item) suggestion(key, label, value, unit, reason string) suggestion {
	return suggestion{ID: it.ID, Name: it.Name, App: it.App, Series: it.Series, Key: key, Label: label,
		Current: it.values[key], Value: value, Unit: unit, Reason: reason}
}

func float(value string) float64 {
	out, _ := strconv.ParseFloat(value, 64)
	return out
}

// ceiling è il massimo da imporre a tutti perché la somma stia in budget: così si
// toglie a chi usa di più, e chi usa poco resta com'è.
func ceiling(sizes []float64, budget float64) float64 {
	sizes = slices.Sorted(slices.Values(sizes))
	for i, size := range sizes {
		if share := budget / float64(len(sizes)-i); size > share {
			return max(0, share)
		}
		budget -= size
	}
	return math.Inf(1)
}

// smallestCache: sotto questa dimensione un database lavora male.
var smallestCache = map[string]float64{"mongodb": 256, "redis": 32}

// suggest propone i valori con cui tutto ci starebbe: prima le cache, che si
// riempiono di sicuro, poi le richieste e le connessioni contemporanee.
func (r *result) suggest(usable int64) {
	steady, peak := r.Steady, r.Peak
	caches, processes := []*item{}, 0
	total := 0.0
	for _, it := range r.Items {
		if !it.Running {
			continue
		}
		for _, l := range it.loads {
			processes += l.Processes
		}
		size := float(it.values["cache"])
		if it.App == "redis" && it.values["cache"] == "0" {
			// un decimo della RAM, o quello che contiene già se è di più
			value := math.Ceil(max(float64(r.Total)/mb/10, float64(it.Steady)/mb*1.2)/32) * 32
			r.Suggestions = append(r.Suggestions, it.suggestion("cache", "Memoria massima", strconv.Itoa(int(value)), "MB",
				"Senza un limite Redis può occupare tutta la RAM e far chiudere gli altri servizi."))
			continue
		}
		if size > 0 {
			caches, total = append(caches, it), total+size
		}
	}
	if excess := float64(steady-usable) / mb; excess > 0 && total > 0 {
		sizes := []float64{}
		for _, it := range caches {
			sizes = append(sizes, float(it.values["cache"]))
		}
		highest := ceiling(sizes, total-excess*1.05)
		for _, it := range caches {
			size := float(it.values["cache"])
			value := max(cmp.Or(smallestCache[it.App], 64), math.Floor(min(size, highest)/16)*16)
			if value >= size {
				continue
			}
			r.Suggestions = append(r.Suggestions, it.suggestion("cache", "Cache dei dati", strconv.Itoa(int(value)), "MB",
				"Tutte le cache insieme non ci stanno: quando si riempiono il sistema comincia a chiudere i servizi."))
			saved := int64((size - value) * mb)
			steady, peak = steady-saved, peak-saved
		}
	}
	if peak <= usable || processes == 0 { // senza siti PHP non si sa chi usa i database
		return
	}
	needed := float64(max(50, (processes+29)/10*10))
	for _, it := range r.Items {
		connections := float(it.values["connections"])
		if !it.Running || !slices.Contains([]string{"mariadb", "mysql", "postgresql"}, it.App) || connections < needed*1.5 {
			continue
		}
		r.Suggestions = append(r.Suggestions, it.suggestion("connections", "Connessioni massime", strconv.Itoa(int(needed)), "connessioni",
			fmt.Sprintf("I siti PHP di questo server ne aprono al massimo %d insieme. Lasciane di più se il database lo usano anche altri programmi.", processes)))
		for _, p := range it.Parts {
			if p.Label == fmt.Sprintf("%d connessioni", int(connections)) {
				peak -= int64(float64(p.Peak) * (1 - needed/connections))
			}
		}
	}
	r.suggestProcesses(peak - usable)
}

// maxSites: oltre, l'elenco non aiuta più.
const maxSites = 5

func (r *result) suggestProcesses(excess int64) {
	type candidate struct {
		*item
		load
	}
	all, total := []candidate{}, 0.0
	for _, it := range r.Items {
		for _, l := range it.loads {
			if it.Running && l.limit > 0 {
				all, total = append(all, candidate{it, l}), total+l.limit*float64(l.Processes)
			}
		}
	}
	if excess <= 0 || total == 0 {
		return
	}
	sizes := []float64{}
	for _, c := range all {
		sizes = append(sizes, c.limit*float64(c.Processes))
	}
	highest := ceiling(sizes, total-float64(excess)/mb)
	slices.SortStableFunc(all, func(a, b candidate) int {
		return cmp.Compare(b.limit*float64(b.Processes), a.limit*float64(a.Processes))
	})
	for _, c := range all[:min(maxSites, len(all))] {
		value := max(2, int(min(highest/c.limit, float64(c.Processes))))
		if value >= c.Processes {
			continue
		}
		next := c.suggestion("processes", "Richieste insieme", strconv.Itoa(value), "processi",
			fmt.Sprintf("Ognuna può usare fino a %.0f MB. In alternativa abbassa la memoria per richiesta del sito.", c.limit))
		domain := c.load.Domain
		next.ID, next.Name, next.Domain, next.Current = domain, domain, &domain, strconv.Itoa(c.Processes)
		r.Suggestions = append(r.Suggestions, next)
	}
}
