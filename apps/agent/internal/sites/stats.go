package sites

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

// Le statistiche di un sito vengono dal suo access.log e dai processi del suo
// utente: nei siti non si aggiunge niente. Ogni cinque minuti se ne scrive una riga
// in stats.jsonl, così in memoria restano solo i contatori in corso. I dettagli in
// tempo reale si raccolgono solo mentre qualcuno guarda.

const (
	statsEvery  = 15 * time.Second
	statsBucket = 5 * time.Minute
	statsKept   = 30 * 24 * time.Hour

	liveStep   = 2 // secondi
	liveWindow = 300
	liveIdle   = time.Minute // senza richieste dal pannello si smette
	// liveSeed è quanto si rilegge del log per non cominciare da un grafico vuoto
	liveSeed = 4 << 20
	// liveNames: durante un attacco indirizzi e pagine diversi sarebbero milioni
	liveNames = 2000
	liveTop   = 10
	// maxStatsRead: oltre si salta avanti, invece di tenere occupata la CPU
	maxStatsRead = 256 << 20
)

// statsLine è una riga di stats.jsonl.
type statsLine struct {
	At       int64       `json:"t"`
	Requests int         `json:"r,omitempty"`
	Bytes    int64       `json:"b,omitempty"`
	Client   int         `json:"e4,omitempty"`
	Server   int         `json:"e5,omitempty"`
	Millis   float64     `json:"ms,omitempty"`   // somma delle durate
	Timed    int         `json:"n,omitempty"`    // quante richieste hanno una durata
	CPU      float64     `json:"cpu,omitempty"`  // secondi
	Memory   int64       `json:"mem,omitempty"`  // media, in byte
	PHP      int         `json:"php,omitempty"`  // massimo dei processi
	Limited  int         `json:"lim,omitempty"`  // secondi al limite dei processi
	Cache    cacheCounts `json:"cache,omitzero"` // solo con la cache di nginx
}

type siteStats struct {
	known   bool // offset è valido
	offset  int64
	uid     int // -1 se il sito non ha un utente suo
	line    statsLine
	cpu     time.Duration // contatore già messo nelle righe
	memory  int64         // somma, da dividere per samples
	samples int64
	trimmed time.Time
	recent  []usageSample // gli ultimi cinque minuti, dalla più vecchia
	pages   counter       // sale sempre: le pagine, senza immagini e altri file

	phpLimit    *int
	memoryLimit *int64
	limitsAt    time.Time

	live *liveStats
}

// usageSample è una lettura della raccolta; cpu è il contatore che sale sempre.
type usageSample struct {
	at     time.Time
	cpu    time.Duration
	memory int64
	pages  counter
}

const (
	usageSamples = 5  // per CPU e RAM: quattro intervalli, un minuto
	pageSamples  = 21 // per i tempi di risposta: con meno di cinque minuti spesso non c'è niente
)

type liveStats struct {
	asked   time.Time
	traffic map[int64]*trafficPoint
	minutes map[int64]*liveMinute
	usage   []usagePoint
	cpu     time.Duration
	cpuAt   time.Time
}

type trafficPoint struct {
	At       int64 `json:"at"`
	Requests int   `json:"requests"`
	Errors   int   `json:"errors"`
	Bytes    int64 `json:"bytes"`
}

type usagePoint struct {
	At     int64   `json:"at"`
	CPU    float64 `json:"cpuPercent"`
	Memory int64   `json:"memoryBytes"`
	PHP    int     `json:"php"`
}

type liveMinute struct {
	total           counter
	statuses        map[int]int
	pages, visitors map[string]*counter
}

type counter struct {
	requests, timed int
	millis          float64
}

func (c *counter) add(h hit) {
	c.requests++
	if h.millis >= 0 {
		c.timed++
		c.millis += h.millis
	}
}

func (c *counter) merge(other *counter) {
	c.requests, c.timed, c.millis = c.requests+other.requests, c.timed+other.timed, c.millis+other.millis
}

func average(millis float64, timed int) *float64 {
	if timed == 0 {
		return nil
	}
	value := math.Round(millis/float64(timed)*10) / 10
	return &value
}

var stats = struct {
	sync.Mutex
	sites map[string]*siteStats
	procs processUsage
}{sites: map[string]*siteStats{}}

// ------------------------------------------------------------------- log

// logFormat è il formato "combined" con in fondo la durata della richiesta, in
// secondi. Il nome cambia per ogni sito perché per nginx è globale.
// extra sono i campi in più della cache.
func (r *record) logFormat(extra string) (name, definition string) {
	name = "nyra_" + siteHash(r.Domain)
	return name, "log_format " + name + ` '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time` + extra + "';\n"
}

// hit è una riga del log degli accessi. Gli altri campi servono solo in tempo
// reale: si leggono con details.
type hit struct {
	status int
	bytes  int64
	millis float64 // -1 se la riga non lo dice: è di prima del formato di Nyra
	head   []byte  // fino all'orario compreso
	target []byte  // "GET /pagina HTTP/1.1"
	cache  string  // vedi cacheLogFields, vuoto se il sito non usa la cache di nginx
}

// parseHit: nginx scrive le virgolette dei visitatori come \x22, quindi quelle che si
// trovano separano sempre i campi.
func parseHit(line []byte) (h hit, ok bool) {
	head, rest, found := bytes.Cut(line, []byte(`] "`))
	if !found {
		return h, false
	}
	target, rest, found := bytes.Cut(rest, []byte(`" `))
	if !found {
		return h, false
	}
	code, rest, _ := bytes.Cut(rest, []byte(" "))
	size, rest, _ := bytes.Cut(rest, []byte(" "))
	status, err := strconv.Atoi(string(code))
	if err != nil {
		return h, false
	}
	h = hit{status: status, millis: -1, head: head, target: target}
	h.bytes, _ = strconv.ParseInt(string(size), 10, 64)
	if last := bytes.LastIndexByte(rest, '"'); last >= 0 {
		duration, cache, _ := strings.Cut(string(bytes.TrimSpace(rest[last+1:])), " ")
		h.cache = cache
		if seconds, err := strconv.ParseFloat(duration, 64); err == nil {
			h.millis = seconds * 1000
		}
	}
	if status == 101 { // un WebSocket dura quanto la connessione, non quanto la risposta
		h.millis = -1
	}
	return h, true
}

// assets sono i file che nginx o il sito servono così come sono: arrivano a decine
// per ogni pagina, in un istante, e nasconderebbero una pagina lenta.
var assets = map[string]bool{
	"css": true, "js": true, "mjs": true, "map": true, "json": true, "txt": true, "xml": true,
	"png": true, "jpg": true, "jpeg": true, "gif": true, "webp": true, "avif": true, "svg": true, "ico": true,
	"woff": true, "woff2": true, "ttf": true, "otf": true, "eot": true,
	"mp4": true, "webm": true, "mp3": true, "pdf": true, "zip": true, "gz": true,
}

func (h hit) isPage() bool {
	fields := bytes.Fields(h.target)
	if len(fields) != 3 {
		return false
	}
	path, _, _ := bytes.Cut(fields[1], []byte("?"))
	return !assets[strings.ToLower(strings.TrimPrefix(filepath.Ext(string(path)), "."))]
}

func (h hit) details() (at int64, visitor, page string, ok bool) {
	open := bytes.LastIndexByte(h.head, '[')
	address, _, found := bytes.Cut(h.head, []byte(" "))
	if open < 0 || !found {
		return 0, "", "", false
	}
	when, err := time.Parse("02/Jan/2006:15:04:05 -0700", string(h.head[open+1:]))
	if err != nil {
		return 0, "", "", false
	}
	page = "(richiesta non valida)"
	if fields := bytes.Fields(h.target); len(fields) == 3 {
		path, _, _ := bytes.Cut(fields[1], []byte("?"))
		page = strings.ToValidUTF8(string(path[:min(len(path), 200)]), "�")
	}
	return when.Unix(), string(address), page, true
}

// readHits legge le righe intere tra from e to e dice dove è arrivato.
func readHits(file io.ReaderAt, from, to int64, handle func(hit)) int64 {
	reader := bufio.NewReaderSize(io.NewSectionReader(file, from, to-from), 64<<10)
	long := false // la riga supera il buffer: si salta
	for {
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			from += int64(len(line))
			long = true
			continue
		}
		if err != nil { // l'ultima riga può essere ancora a metà
			return from
		}
		from += int64(len(line))
		if h, ok := parseHit(line); ok && !long {
			handle(h)
		}
		long = false
	}
}

func (r *record) accessLog() string { return filepath.Join(siteDir(r.Domain), "logs", "access.log") }

// read conta le richieste nuove.
func (s *siteStats) read(r *record) error {
	file, err := os.Open(r.accessLog())
	if errors.Is(err, fs.ErrNotExist) {
		s.known, s.offset = true, 0
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	size := info.Size()
	switch {
	case !s.known: // la prima volta si parte da adesso
		s.known, s.offset = true, size
	case size < s.offset: // logrotate lo ha svuotato
		s.offset = 0
	case size-s.offset > maxStatsRead:
		s.offset = size - maxStatsRead
	}
	s.offset = readHits(file, s.offset, size, func(h hit) {
		s.line.add(h)
		if h.millis >= 0 && h.isPage() {
			s.pages.add(h)
		}
		if s.live != nil {
			s.live.add(h)
		}
	})
	return nil
}

func (l *statsLine) add(h hit) {
	if h.cache != "" {
		l.Cache.add(h)
	}
	l.Requests++
	l.Bytes += h.bytes
	switch {
	case h.status >= 500:
		l.Server++
	case h.status >= 400:
		l.Client++
	}
	if h.millis >= 0 {
		l.Millis += h.millis
		l.Timed++
	}
}

func (l *liveStats) add(h hit) {
	at, visitor, page, ok := h.details()
	if !ok || at < time.Now().Unix()-liveWindow {
		return
	}
	at -= at % liveStep
	point := l.traffic[at]
	if point == nil {
		point = &trafficPoint{At: at}
		l.traffic[at] = point
	}
	point.Requests++
	point.Bytes += h.bytes
	if h.status >= 500 {
		point.Errors++
	}
	minute := l.minutes[at/60]
	if minute == nil {
		minute = &liveMinute{statuses: map[int]int{}, pages: map[string]*counter{}, visitors: map[string]*counter{}}
		l.minutes[at/60] = minute
	}
	minute.total.add(h)
	minute.statuses[h.status]++
	count := func(names map[string]*counter, name string) {
		c := names[name]
		if c == nil {
			if len(names) >= liveNames {
				return
			}
			c = &counter{}
			names[name] = c
		}
		c.add(h)
	}
	count(minute.pages, page)
	count(minute.visitors, visitor)
}

// drop toglie ciò che è uscito dalla finestra.
func (l *liveStats) drop(now int64) {
	for at := range l.traffic {
		if at < now-liveWindow-liveStep {
			delete(l.traffic, at)
		}
	}
	for minute := range l.minutes {
		if minute < (now-liveWindow)/60 {
			delete(l.minutes, minute)
		}
	}
	l.usage = slices.DeleteFunc(l.usage, func(p usagePoint) bool { return p.At < now-liveWindow })
}

// --------------------------------------------------------------- raccolta

// WatchStats raccoglie le statistiche di tutti i siti.
func WatchStats() {
	for {
		collectStats(time.Now())
		time.Sleep(statsEvery)
	}
}

func collectStats(now time.Time) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("panic while collecting statistics: %v\n%s", r, debug.Stack())
		}
	}()
	stats.Lock()
	defer stats.Unlock()
	all := records()
	present := map[string]bool{}
	for _, r := range all {
		present[r.Domain] = true
		stateOf(r)
	}
	for domain := range stats.sites {
		if !present[domain] {
			delete(stats.sites, domain)
		}
	}
	stats.procs.scan(statsUsers(), now)
	for _, r := range all {
		s := stateOf(r)
		if s.live != nil && now.Sub(s.live.asked) > liveIdle {
			s.live = nil
		}
		if err := s.read(r); err != nil {
			log.Printf("statistics of %s: %v", r.Domain, err)
		}
		s.sample(r, now)
		if err := s.flush(r, now); err != nil {
			log.Printf("statistics of %s: %v", r.Domain, err)
		}
	}
}

func stateOf(r *record) *siteStats {
	s := stats.sites[r.Domain]
	if s == nil {
		s = &siteStats{uid: -1}
		stats.sites[r.Domain] = s
	}
	if s.uid < 0 && r.User != "" {
		if uid, _, err := ids(r.User); err == nil {
			s.uid = uid
			s.cpu = stats.procs.of(uid).cpu
		}
	}
	return s
}

func statsUsers() map[int]bool {
	out := map[int]bool{}
	for _, s := range stats.sites {
		if s.uid >= 0 {
			out[s.uid] = true
		}
	}
	return out
}

func (s *siteStats) sample(r *record, now time.Time) {
	usage := stats.procs.of(s.uid) // niente se il sito non ha un utente suo
	s.remember(usageSample{now, usage.cpu, usage.memory, s.pages})
	if s.uid < 0 {
		return
	}
	s.limits(r, now)
	s.line.CPU += (usage.cpu - s.cpu).Seconds()
	s.cpu = usage.cpu
	s.memory += usage.memory
	s.samples++
	s.line.PHP = max(s.line.PHP, usage.php)
	if s.phpLimit != nil && usage.php >= *s.phpLimit {
		s.line.Limited += int(statsEvery.Seconds())
	}
}

func (s *siteStats) remember(sample usageSample) {
	s.recent = append(s.recent, sample)
	if len(s.recent) > pageSamples {
		s.recent = slices.Delete(s.recent, 0, len(s.recent)-pageSamples)
	}
}

// average è la media dell'ultimo minuto; ok è false finché non ci sono due letture.
func (s *siteStats) average(cores int) (percent float64, memory int64, ok bool) {
	if len(s.recent) < 2 {
		return 0, 0, false
	}
	recent := s.recent[max(0, len(s.recent)-usageSamples):]
	first, last := recent[0], recent[len(recent)-1]
	percent = (last.cpu - first.cpu).Seconds() / last.at.Sub(first.at).Seconds() / float64(cores) * 100
	for _, sample := range recent {
		memory += sample.memory
	}
	return math.Round(min(100, max(0, percent))*10) / 10, memory / int64(len(recent)), true
}

// response è il tempo medio delle pagine negli ultimi cinque minuti.
func (s *siteStats) response() (pages int, millis *float64) {
	if len(s.recent) == 0 {
		return 0, nil
	}
	first, last := s.recent[0].pages, s.recent[len(s.recent)-1].pages
	pages = last.timed - first.timed
	return pages, average(last.millis-first.millis, pages)
}

// limits rilegge ogni tanto quanto può usare il sito.
func (s *siteStats) limits(r *record, now time.Time) {
	if now.Sub(s.limitsAt) < time.Minute {
		return
	}
	s.limitsAt, s.phpLimit, s.memoryLimit = now, nil, nil
	load := r.load()
	if load == nil {
		return
	}
	switch load.App {
	case "php", "lsphp": // FrankenPHP usa thread: da fuori non si contano
		s.phpLimit = &load.Processes
	case "node":
		if megabytes := MemoryLimitMB(load.MemoryLimit); megabytes != nil {
			limit := int64(*megabytes) << 20
			s.memoryLimit = &limit
		}
	}
}

func (r *record) statsFile() string { return filepath.Join(siteDir(r.Domain), "stats.jsonl") }

// flush scrive la riga quando sono passati i cinque minuti.
func (s *siteStats) flush(r *record, now time.Time) error {
	start := now.Truncate(statsBucket).Unix()
	if s.line.At == 0 {
		s.line.At = start
	}
	if s.line.At == start {
		return nil
	}
	line := s.line
	s.line = statsLine{At: start}
	if s.samples > 0 {
		line.Memory = s.memory / s.samples
	}
	s.memory, s.samples = 0, 0
	line.CPU, line.Millis = math.Round(line.CPU*1000)/1000, math.Round(line.Millis)
	path := r.statsFile()
	if line == (statsLine{At: line.At}) && exists(path) {
		return nil // un sito fermo non riempie il disco; la prima riga dice da quando si conta
	}
	content, err := json.Marshal(line)
	if err != nil {
		return err
	}
	// senza creare la cartella: il sito può essere appena stato eliminato
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = file.Write(append(content, '\n'))
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	if now.Sub(s.trimmed) < 24*time.Hour {
		return nil
	}
	s.trimmed = now
	return trimStats(path, now.Add(-statsKept).Unix())
}

// trimStats toglie le righe più vecchie. La prima che resta dice ancora da quando
// si conta.
func trimStats(path string, oldest int64) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	kept, dropped := []byte{}, false
	for line := range bytes.Lines(content) {
		var l statsLine
		if json.Unmarshal(line, &l) != nil || l.At < oldest {
			dropped = true
			continue
		}
		if dropped && len(kept) == 0 && l.At > oldest {
			first, _ := json.Marshal(statsLine{At: oldest})
			kept = append(append(kept, first...), '\n')
		}
		kept = append(kept, line...)
	}
	if !dropped {
		return nil
	}
	return system.WriteAtomic(path, kept, 0o644)
}

// ------------------------------------------------------------- operazioni

type statsServer struct {
	Cores       int    `json:"cores"`
	TotalMemory int64  `json:"totalMemoryBytes"`
	Resources   bool   `json:"resources"`
	PHPLimit    *int   `json:"phpLimit"`
	MemoryLimit *int64 `json:"memoryLimitBytes"`
}

func (s *siteStats) server() statsServer {
	return statsServer{runtime.NumCPU(), system.ReadMemory().Total, s.uid >= 0 && stats.procs.supported, s.phpLimit, s.memoryLimit}
}

type siteUsage struct {
	Domain      string   `json:"domain"`
	CPU         *float64 `json:"cpuPercent"`
	Memory      *int64   `json:"memoryBytes"`
	MemoryLimit *int64   `json:"memoryLimitBytes"`
	Pages       int      `json:"pages"`
	Average     *float64 `json:"averageMs"`
}

// StatsUsage dice quanto usa ogni sito. Non misura niente: riassume le ultime
// letture della raccolta, così la può chiedere anche un elenco sempre aperto.
func StatsUsage(*protocol.Request) (any, error) {
	stats.Lock()
	defer stats.Unlock()
	out := []siteUsage{}
	for domain, s := range stats.sites {
		percent, memory, ok := s.average(runtime.NumCPU())
		if !ok {
			continue
		}
		site := siteUsage{Domain: domain, MemoryLimit: s.memoryLimit}
		if s.uid >= 0 && stats.procs.supported {
			site.CPU, site.Memory = &percent, &memory
		}
		site.Pages, site.Average = s.response()
		out = append(out, site)
	}
	slices.SortFunc(out, func(a, b siteUsage) int { return cmp.Compare(a.Domain, b.Domain) })
	return map[string]any{"cores": runtime.NumCPU(), "totalMemoryBytes": system.ReadMemory().Total, "sites": out}, nil
}

type topItem struct {
	Name     string   `json:"name"`
	Requests int      `json:"requests"`
	Average  *float64 `json:"averageMs"`
}

type statusCount struct {
	Status   int `json:"status"`
	Requests int `json:"requests"`
}

type liveResult struct {
	statsServer
	Step     int64          `json:"step"`
	Traffic  []trafficPoint `json:"traffic"`
	Usage    []usagePoint   `json:"usage"`
	Requests int            `json:"requests"`
	Average  *float64       `json:"averageMs"`
	Statuses []statusCount  `json:"statuses"`
	Pages    []topItem      `json:"pages"`
	Visitors []topItem      `json:"visitors"`
}

// LiveStats restituisce gli ultimi cinque minuti. Come AppStatus non prende il
// blocco dei siti.
func LiveStats(request *protocol.Request) (any, error) {
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	stats.Lock()
	defer stats.Unlock()
	now := time.Now()
	s := stateOf(r)
	s.limits(r, now)
	if err := s.read(r); err != nil {
		return nil, err
	}
	if s.live == nil {
		s.live = &liveStats{traffic: map[int64]*trafficPoint{}, minutes: map[int64]*liveMinute{}}
		s.seed(r)
	}
	s.live.asked = now
	stats.procs.scan(statsUsers(), now)
	s.live.measure(stats.procs.of(s.uid), now)
	s.live.drop(now.Unix())
	out := s.live.result(now.Unix())
	out.statsServer = s.server()
	return out, nil
}

// seed rilegge la fine del log, già contata nelle righe.
func (s *siteStats) seed(r *record) {
	file, err := os.Open(r.accessLog())
	if err != nil {
		return
	}
	defer file.Close()
	from := max(0, s.offset-liveSeed)
	first := from > 0 // comincia a metà di una riga
	readHits(file, from, s.offset, func(h hit) {
		if !first {
			s.live.add(h)
		}
		first = false
	})
}

func (l *liveStats) measure(usage usage, now time.Time) {
	elapsed := now.Sub(l.cpuAt)
	if !l.cpuAt.IsZero() {
		if elapsed < 1500*time.Millisecond { // guardano in due
			return
		}
		percent := (usage.cpu - l.cpu).Seconds() / elapsed.Seconds() / float64(runtime.NumCPU()) * 100
		l.usage = append(l.usage, usagePoint{now.Unix(), math.Round(min(100, max(0, percent))*10) / 10, usage.memory, usage.php})
	}
	l.cpu, l.cpuAt = usage.cpu, now
}

func (l *liveStats) result(now int64) liveResult {
	out := liveResult{Step: liveStep, Traffic: []trafficPoint{}, Usage: append([]usagePoint{}, l.usage...), Statuses: []statusCount{}}
	end := now - now%liveStep // quello in corso è ancora incompleto
	for at := end - liveWindow; at < end; at += liveStep {
		point := trafficPoint{At: at}
		if known := l.traffic[at]; known != nil {
			point = *known
		}
		out.Traffic = append(out.Traffic, point)
	}
	total, statuses := counter{}, map[int]int{}
	pages, visitors := map[string]*counter{}, map[string]*counter{}
	merge := func(into, from map[string]*counter) {
		for name, c := range from {
			if into[name] == nil {
				into[name] = &counter{}
			}
			into[name].merge(c)
		}
	}
	for _, minute := range l.minutes {
		total.merge(&minute.total)
		for status, requests := range minute.statuses {
			statuses[status] += requests
		}
		merge(pages, minute.pages)
		merge(visitors, minute.visitors)
	}
	out.Requests, out.Average = total.requests, average(total.millis, total.timed)
	for status, requests := range statuses {
		out.Statuses = append(out.Statuses, statusCount{status, requests})
	}
	slices.SortFunc(out.Statuses, func(a, b statusCount) int { return a.Status - b.Status })
	out.Pages, out.Visitors = topOf(pages), topOf(visitors)
	return out
}

func topOf(names map[string]*counter) []topItem {
	out := make([]topItem, 0, len(names))
	for name, c := range names {
		out = append(out, topItem{name, c.requests, average(c.millis, c.timed)})
	}
	slices.SortFunc(out, func(a, b topItem) int {
		return cmp.Or(b.Requests-a.Requests, strings.Compare(a.Name, b.Name))
	})
	return out[:min(len(out), liveTop)]
}

type historyPoint struct {
	At       int64    `json:"at"`
	Requests int      `json:"requests"`
	Bytes    int64    `json:"bytes"`
	Client   int      `json:"clientErrors"`
	Server   int      `json:"serverErrors"`
	Average  *float64 `json:"averageMs"`
	CPU      float64  `json:"cpuPercent"`
	Memory   int64    `json:"memoryBytes"`
	PHP      int      `json:"phpPeak"`
	Limited  int      `json:"limitedSeconds"`
}

// statsRanges: quanto si guarda indietro e ogni quanto c'è un punto, in secondi.
var statsRanges = map[string][2]int64{
	"24h": {24 * 3600, 300}, "7d": {7 * 24 * 3600, 3600}, "30d": {30 * 24 * 3600, 4 * 3600},
}

func StatsHistory(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r := readRecord(payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	stats.Lock()
	s := stateOf(r)
	s.limits(r, time.Now())
	server := s.server()
	stats.Unlock()
	file, err := os.Open(r.statsFile())
	if errors.Is(err, fs.ErrNotExist) {
		file = nil
	} else if err != nil {
		return nil, err
	} else {
		defer file.Close()
	}
	span := statsRanges[payload.String("range")]
	points := []historyPoint{}
	if file != nil {
		if points, err = history(file, time.Now().Unix(), span[0], span[1], server.Cores); err != nil {
			return nil, err
		}
	}
	return struct {
		statsServer
		Step   int64          `json:"step"`
		Points []historyPoint `json:"points"`
	}{server, span[1], points}, nil
}

// history raggruppa le righe. Un periodo senza righe è a zero, ma solo da quando si
// è cominciato a contare.
func history(file io.Reader, now, window, step int64, cores int) ([]historyPoint, error) {
	bucket := int64(statsBucket.Seconds())
	end := now - now%bucket // le righe complete arrivano fin qui
	from := (end - window) / step * step
	groups, since := map[int64]*statsLine{}, int64(0)
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		var l statsLine
		if json.Unmarshal(lines.Bytes(), &l) != nil {
			continue // una riga a metà per un'interruzione
		}
		if since == 0 {
			since = l.At
		}
		if l.At < from {
			continue
		}
		at := l.At / step * step
		g := groups[at]
		if g == nil {
			g = &statsLine{At: at}
			groups[at] = g
		}
		g.Requests, g.Bytes, g.Client, g.Server = g.Requests+l.Requests, g.Bytes+l.Bytes, g.Client+l.Client, g.Server+l.Server
		g.Millis, g.Timed, g.CPU, g.Memory = g.Millis+l.Millis, g.Timed+l.Timed, g.CPU+l.CPU, g.Memory+l.Memory
		g.PHP, g.Limited = max(g.PHP, l.PHP), g.Limited+l.Limited
	}
	out := []historyPoint{}
	if since == 0 {
		return out, lines.Err()
	}
	for at := max(from, since/step*step); at < end; at += step {
		g := groups[at]
		if g == nil {
			g = &statsLine{}
		}
		// il primo e l'ultimo gruppo possono essere incompleti
		seconds := max(bucket, min(at+step, end)-max(at, since))
		out = append(out, historyPoint{at, g.Requests, g.Bytes, g.Client, g.Server, average(g.Millis, g.Timed),
			math.Round(min(100, g.CPU/float64(seconds)/float64(cores)*100)*100) / 100, g.Memory / (seconds / bucket), g.PHP, g.Limited})
	}
	return out, lines.Err()
}
