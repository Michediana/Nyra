package stack

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"nyra/agent/internal/protocol"
)

// Le impostazioni più usate di ogni app, modificabili da un modulo invece che
// dal file. Il file resta l'unica fonte: qui si legge e si cambia solo il valore
// delle direttive descritte in settings_catalog.go.

type settingOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type setting struct {
	Key   string `json:"key"`
	Group string `json:"group"`
	Label string `json:"label"`
	Hint  string `json:"hint"`
	// Kind: size (in MB), number, switch ("on" o "off"), choice, timezone,
	// functions (nomi di funzioni separati da virgole)
	Kind string `json:"kind"`
	Unit string `json:"unit"`
	Min  int    `json:"min"`
	Max  int    `json:"max"`
	// Zero dice cosa significa 0, se è un valore speciale
	Zero    string          `json:"zero"`
	Options []settingOption `json:"options"`
	// Directive è il nome nel file, Default il valore del programma se non c'è
	Directive string `json:"directive"`
	Default   string `json:"default"`

	block string // dove sta, se file.blocks non lo dice
	// along è una direttiva che va tenuta almeno uguale, con margin in più
	along  string
	margin int
	// Una dimensione senza unità vale mb MB, 0 se è in byte. Si scrive con suffix
	mb     float64
	suffix string
	words  [2]string // come si scrivono on e off
	// perSite: si può scegliere anche per un solo sito. siteHint prende allora il
	// posto di Hint, se non è vuoto
	perSite  bool
	siteHint string
}

// settingsFile dice in quale file sono le impostazioni di un'app.
type settingsFile struct {
	name   string
	syntax syntax
	// blocks sono i blocchi equivalenti letti dal programma, prima quello in cui
	// aggiungere; nil se ogni impostazione sta in setting.block
	blocks func(series string) []string
	list   []setting
	// overrides è un file dei dati che il programma legge dopo: vince
	overrides string
	// memory stima la RAM, nil se dipende dai siti
	memory func(v settingValues) []MemoryPart
	// check controlla i valori tra loro, nil se non serve
	check func(v settingValues) error
}

type settingState struct {
	setting
	// Value è null se il valore scritto non è tra quelli che il modulo sa
	// mostrare: allora è in Raw
	Value *string `json:"value"`
	Raw   *string `json:"raw"`
	// Overridden: un altro file vince su questo
	Overridden *string `json:"overridden"`
}

type settingsResult struct {
	File string `json:"file"`
	// Version va rimandata per salvare
	Version  string         `json:"version"`
	Settings []settingState `json:"settings"`
}

func (s *setting) blocksIn(file *settingsFile, series string) []string {
	if file.blocks == nil {
		return []string{s.block}
	}
	return file.blocks(series)
}

func unquoted(value string) string {
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		return value[1 : len(value)-1]
	}
	return value
}

// emptyOption è la scelta che nel file è un valore vuoto: un menu non può avere
// una voce senza valore.
const emptyOption = "-"

var functionNames = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*(,[A-Za-z_][A-Za-z0-9_]*)*)?$`)

// functions toglie spazi, doppioni e virgole di troppo.
func functions(text string) (string, bool) {
	out := []string{}
	for name := range strings.SplitSeq(text, ",") {
		if name = strings.TrimSpace(name); name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	list := strings.Join(out, ",")
	return list, functionNames.MatchString(list)
}

var sizeText = regexp.MustCompile(`^(\d+(?:\.\d+)?)\s*([kmgt]?)(?:i?b)?$`)

// parse traduce un valore del file; ok è falso se il modulo non lo sa mostrare.
func (s *setting) parse(raw string) (value string, ok bool) {
	raw = strings.TrimSpace(unquoted(raw))
	lower := strings.ToLower(raw)
	switch s.Kind {
	case "size":
		match := sizeText.FindStringSubmatch(lower)
		if match == nil {
			return "", false
		}
		number, err := strconv.ParseFloat(match[1], 64)
		if err != nil {
			return "", false
		}
		scale := map[string]float64{"": cmp.Or(s.mb, 1.0/(1<<20)), "k": 1.0 / 1024, "m": 1, "g": 1024, "t": 1 << 20}[match[2]]
		return strconv.FormatFloat(math.Round(number*scale*1000)/1000, 'f', -1, 64), true
	case "number":
		number, err := strconv.Atoi(strings.TrimSuffix(lower, "s"))
		return strconv.Itoa(number), err == nil && number >= 0
	case "switch":
		if slices.Contains([]string{"on", "1", "yes", "true", "stdout"}, lower) {
			return "on", true
		}
		return "off", slices.Contains([]string{"off", "0", "no", "false", "none", ""}, lower)
	case "functions":
		return functions(raw)
	case "choice":
		if raw == "" {
			raw = emptyOption
		}
		for _, option := range s.Options {
			if strings.EqualFold(option.Value, raw) {
				return option.Value, true
			}
		}
		return "", false
	}
	return raw, timezoneName.MatchString(raw)
}

var timezoneName = regexp.MustCompile(`^[A-Za-z_]{1,30}(/[A-Za-z0-9_+-]{1,30}){0,2}$`)

// format controlla un valore scelto nel modulo e lo scrive come nel file.
func (s *setting) format(value string) (string, error) {
	switch s.Kind {
	case "size", "number":
		number, err := strconv.Atoi(value)
		if err != nil || (number < s.Min || number > s.Max) && !(number == 0 && s.Zero != "") {
			return "", fmt.Errorf("%s: serve un numero intero da %d a %d", s.Label, s.Min, s.Max)
		}
		return s.write(number), nil
	case "switch":
		if value != "on" && value != "off" {
			return "", fmt.Errorf("%s: valore non valido", s.Label)
		}
		if value == "on" {
			return cmp.Or(s.words[0], "on"), nil
		}
		return cmp.Or(s.words[1], "off"), nil
	case "choice":
		if !slices.ContainsFunc(s.Options, func(o settingOption) bool { return o.Value == value }) {
			return "", fmt.Errorf("%s: valore non valido", s.Label)
		}
		if value == emptyOption {
			return `""`, nil
		}
		return value, nil
	case "functions":
		list, ok := functions(value)
		if !ok {
			return "", fmt.Errorf("%s: servono nomi di funzioni separati da virgole", s.Label)
		}
		return list, nil
	}
	if !timezoneName.MatchString(value) {
		return "", fmt.Errorf("%s: valore non valido", s.Label)
	}
	if _, err := time.LoadLocation(value); err != nil && !Simulated() {
		return "", fmt.Errorf("%s: %q non è un fuso orario conosciuto", s.Label, value)
	}
	return `"` + value + `"`, nil
}

func (s *setting) write(number int) string {
	if s.Kind == "size" && s.suffix == "" && s.mb != 0 {
		return strconv.FormatFloat(float64(number)/s.mb, 'f', -1, 64)
	}
	if number == 0 { // "0MB" non piace a tutti
		return "0"
	}
	return strconv.Itoa(number) + s.suffix
}

// read restituisce il valore che vale; raw è nil se nel file non c'è.
func (file *settingsFile) read(s *setting, found []directive, series string) (value, raw *string) {
	blocks := s.blocksIn(file, series)
	d := file.syntax.lookup(found, blocks, s.Directive)
	if d == nil {
		value = &s.Default
	} else {
		text := d.value
		if len(text) > 200 {
			text = strings.ToValidUTF8(text[:200], "") + "…"
		}
		raw = &text
		if parsed, ok := s.parse(d.value); ok {
			value = &parsed
		}
	}
	if s.along == "" || value == nil {
		return value, raw
	}
	// conta il più piccolo dei due; 0 vuol dire senza limite
	if other := file.syntax.lookup(found, blocks, s.along); other != nil {
		if parsed, ok := s.parse(other.value); ok && parsed != "0" && number(parsed) < number(*value) {
			value = &parsed
		}
	}
	return value, raw
}

func number(value string) float64 {
	out, _ := strconv.ParseFloat(value, 64)
	return out
}

func (file *settingsFile) states(i Instance, content string) []settingState {
	found, out := file.syntax.scan(content), []settingState{}
	overrides := ""
	if file.overrides != "" {
		text, _ := os.ReadFile(i.Data(file.overrides))
		overrides = string(text)
	}
	for _, s := range file.list {
		state := settingState{setting: s}
		if state.Options == nil {
			state.Options = []settingOption{}
		}
		state.Value, state.Raw = file.read(&s, found, i.Series)
		if overrides != "" && regexp.MustCompile(`(?m)(^|")`+regexp.QuoteMeta(s.Directive)+`("|\s*=)`).MatchString(overrides) {
			name := filepath.Base(file.overrides)
			state.Overridden = &name
		}
		out = append(out, state)
	}
	return out
}

// change restituisce il testo con i valori nuovi. Alla fine li rilegge: se il
// file è scritto in un modo inatteso è meglio un errore di una modifica sbagliata.
func (file *settingsFile) change(content, series string, values map[string]string) (string, error) {
	for _, key := range slices.Sorted(maps.Keys(values)) {
		index := slices.IndexFunc(file.list, func(s setting) bool { return s.Key == key })
		if index < 0 {
			return "", fmt.Errorf("impostazione sconosciuta: %s", key)
		}
		s := &file.list[index]
		text, err := s.format(values[key])
		if err != nil {
			return "", err
		}
		blocks := s.blocksIn(file, series)
		if content, err = file.syntax.set(content, blocks, s.Directive, text); err != nil {
			return "", err
		}
		if s.along != "" {
			wanted, _ := strconv.Atoi(values[key])
			if content, err = file.syntax.set(content, blocks, s.along, s.write(wanted+s.margin)); err != nil {
				return "", err
			}
		}
	}
	found := file.syntax.scan(content)
	for key, wanted := range values {
		s := &file.list[slices.IndexFunc(file.list, func(s setting) bool { return s.Key == key })]
		if s.Kind == "functions" {
			wanted, _ = functions(wanted)
		}
		if value, _ := file.read(s, found, series); value == nil || *value != wanted {
			return "", fmt.Errorf("%s: %w", s.Label, errLayout)
		}
	}
	if file.check != nil {
		all := settingValues{}
		for i := range file.list {
			if value, _ := file.read(&file.list[i], found, series); value != nil {
				all[file.list[i].Key] = *value
			}
		}
		if err := file.check(all); err != nil {
			return "", err
		}
	}
	return content, nil
}

func settingsOf(app *recipe, instance *Instance) (*settingsFile, string, error) {
	file := appSettings[app.ID]
	if file == nil {
		return nil, "", fmt.Errorf("%s non ha impostazioni", instance.Name)
	}
	content, err := readConfig(pathsOf(*instance), file.name)
	return file, string(content), err
}

func Settings(request *protocol.Request) (any, error) {
	app, instance, err := configurable(request)
	if err != nil {
		return nil, err
	}
	file, content, err := settingsOf(app, instance)
	if err != nil {
		return nil, err
	}
	return settingsResult{instance.Config(file.name), configVersion([]byte(content)), file.states(*instance, content)}, nil
}

// Values legge un oggetto di testi, come le impostazioni da cambiare.
func Values(payload protocol.Object, key string) map[string]string {
	object, _ := payload.Object(key)
	out := map[string]string{}
	for name := range object {
		out[name] = object.String(name)
	}
	return out
}

func WriteSettings(request *protocol.Request) (any, error) {
	app, instance, err := configurable(request)
	if err != nil {
		return nil, err
	}
	file, old, err := settingsOf(app, instance)
	if err != nil {
		return nil, err
	}
	if configVersion([]byte(old)) != request.Operation.Payload.String("version") {
		return nil, errors.New("il file è cambiato da quando hai aperto le impostazioni: riaprile e riprova")
	}
	clean, err := CleanConfig(old)
	if err != nil {
		return nil, err
	}
	content, err := file.change(clean, instance.Series, Values(request.Operation.Payload, "values"))
	if err != nil {
		return nil, err
	}
	return startConfig(app, *instance, file.name, old, content)
}
