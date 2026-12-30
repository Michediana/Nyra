package stack

import (
	"errors"
	"regexp"
	"strings"
)

// Lettura e modifica di una singola direttiva nei file di configurazione delle
// app, ognuno con la sua sintassi. Si tocca solo il valore: commenti, ordine e
// ciò che Nyra non conosce restano com'erano.

// directive è una direttiva trovata in un file. Quelle con name vuoto indicano
// dove comincia il blocco block.
type directive struct {
	block, name, value string
	start, end         int // il valore nel testo
	// whole è l'inizio dell'intera direttiva, se va riscritta tutta: in my.cnf
	// "skip-x" e "x" da solo sono modi di scrivere "x = OFF" e "x = ON"
	whole int
	bare  bool
}

type syntax struct {
	scan func(text string) []directive
	// add aggiunge una direttiva che non c'è
	add func(text string, found []directive, block, name, value string) (string, error)
	// anyCase: maiuscole e minuscole nei nomi sono uguali
	anyCase bool
}

var errLayout = errors.New("il file è scritto in un modo che il pannello non sa modificare: usa la scheda File")

// lookup restituisce la direttiva che vale: in tutti questi formati l'ultima.
func (s syntax) lookup(found []directive, blocks []string, name string) *directive {
	for i := len(found) - 1; i >= 0; i-- {
		d := &found[i]
		if d.name != name && !(s.anyCase && strings.EqualFold(d.name, name)) {
			continue
		}
		for _, block := range blocks {
			if d.block == block {
				return d
			}
		}
	}
	return nil
}

func (s syntax) set(text string, blocks []string, name, value string) (string, error) {
	found := s.scan(text)
	if d := s.lookup(found, blocks, name); d != nil {
		if d.bare {
			return text[:d.whole] + name + " = " + value + text[d.end:], nil
		}
		return text[:d.start] + value + text[d.end:], nil
	}
	// nel primo dei blocchi equivalenti che c'è
	block := blocks[0]
	for _, candidate := range blocks {
		if opening(found, candidate) != nil {
			block = candidate
			break
		}
	}
	return s.add(text, found, block, name, value)
}

func opening(found []directive, block string) *directive {
	for i := range found {
		if found[i].name == "" && found[i].block == block {
			return &found[i]
		}
	}
	return nil
}

// eachLine chiama visit con ogni riga senza spazi attorno e la sua posizione.
func eachLine(text string, visit func(line string, at int)) {
	at := 0
	for line := range strings.Lines(text) {
		trimmed := strings.TrimLeft(line, " \t")
		visit(strings.TrimRight(trimmed, " \t\r\n"), at+len(line)-len(trimmed))
		at += len(line)
	}
}

// uncommented taglia il commento in fondo a un valore, fuori dalle virgolette.
func uncommented(value string, marks string) string {
	quote := byte(0)
	for i := 0; i < len(value); i++ {
		switch c := value[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case strings.IndexByte(marks, c) >= 0:
			return strings.TrimRight(value[:i], " \t")
		}
	}
	return value
}

func appended(text, line string) string {
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text + line + "\n"
}

// insertAfterLine aggiunge righe dopo quella che contiene la posizione at.
func insertAfterLine(text string, at int, lines string) string {
	if next := strings.IndexByte(text[at:], '\n'); next >= 0 {
		return text[:at+next+1] + lines + "\n" + text[at+next+1:]
	}
	return text + "\n" + lines + "\n"
}

// scanINI legge sezioni e righe "nome = valore". Il valore può mancare.
func scanINI(text, comments, trailing string) []directive {
	out, section := []directive{}, ""
	eachLine(text, func(line string, at int) {
		if line == "" || strings.IndexByte(comments, line[0]) >= 0 {
			return
		}
		if line[0] == '[' {
			if end := strings.IndexByte(line, ']'); end > 0 {
				section = strings.TrimSpace(line[1:end])
				out = append(out, directive{block: section, start: at, end: at})
			}
			return
		}
		line = uncommented(line, trailing)
		name, value, assigned := strings.Cut(line, "=")
		trimmed := strings.TrimLeft(value, " \t")
		end := at + len(line)
		out = append(out, directive{block: section, name: strings.TrimSpace(name), value: trimmed,
			start: end - len(trimmed), end: end, whole: at, bare: !assigned})
	})
	return out
}

// phpSyntax: le sezioni [PATH=…] e [HOST=…] valgono solo per alcuni indirizzi,
// le altre sono titoli senza significato.
var phpSyntax = syntax{
	scan: func(text string) []directive {
		out := scanINI(text, ";#", ";")
		for i := range out {
			if !phpConditional(out[i].block) {
				out[i].block = ""
			}
		}
		return out
	},
	add: func(text string, found []directive, _, name, value string) (string, error) {
		if len(found) > 0 && found[len(found)-1].block != "" {
			text = appended(text, "[PHP]")
		}
		return appended(text, name+" = "+value), nil
	},
}

func phpConditional(section string) bool {
	section = strings.ToUpper(section)
	return strings.HasPrefix(section, "PATH=") || strings.HasPrefix(section, "HOST=")
}

// mysqlSyntax: nei nomi "-" e "_" sono uguali, "loose_" non conta.
var mysqlSyntax = syntax{
	scan: func(text string) []directive {
		out := scanINI(text, "#;!", "#")
		for i := range out {
			d := &out[i]
			d.name = strings.TrimPrefix(strings.ReplaceAll(d.name, "-", "_"), "loose_")
			if !d.bare {
				continue
			}
			d.value = "ON"
			for _, prefix := range []string{"skip_", "disable_"} {
				if name, ok := strings.CutPrefix(d.name, prefix); ok {
					d.name, d.value = name, "OFF"
				}
			}
		}
		return out
	},
	add: func(text string, found []directive, block, name, value string) (string, error) {
		line := name + " = " + value
		for i := len(found) - 1; i >= 0; i-- { // in fondo alla sezione
			if found[i].block == block {
				return insertAfterLine(text, found[i].end, line), nil
			}
		}
		return appended(text, "\n["+block+"]\n"+line), nil
	},
}

// spacedSyntax: una direttiva per riga, "nome valore". separator è ciò che si
// scrive tra i due, comments i segni che chiudono la riga.
func spacedSyntax(separator, comments string) syntax {
	return syntax{
		anyCase: true,
		scan: func(text string) []directive {
			out, depth := []directive{}, 0
			eachLine(text, func(line string, at int) {
				switch {
				case line == "" || line[0] == '#':
					return
				case strings.HasPrefix(line, "</"): // i blocchi di Apache
					depth--
					return
				case line[0] == '<':
					depth++
					return
				}
				line = uncommented(line, comments)
				name := line
				if end := strings.IndexAny(line, " \t="); end >= 0 {
					name = line[:end]
				}
				value := strings.TrimLeft(line[len(name):], " \t")
				if separator == " = " {
					value = strings.TrimLeft(strings.TrimPrefix(value, "="), " \t")
				}
				block := ""
				if depth > 0 {
					block = "<>"
				}
				end := at + len(line)
				out = append(out, directive{block: block, name: name, value: value, start: end - len(value), end: end})
			})
			return out
		},
		add: func(text string, _ []directive, _, name, value string) (string, error) {
			return appended(text, name+separator+value), nil
		},
	}
}

var (
	redisSyntax    = spacedSyntax(" ", "")
	apacheSyntax   = spacedSyntax(" ", "")
	postgresSyntax = spacedSyntax(" = ", "#")
)

func addToBlock(end, step string) func(string, []directive, string, string, string) (string, error) {
	return func(text string, found []directive, block, name, value string) (string, error) {
		line := name + " " + value + end
		if block == "" {
			return line + "\n" + text, nil
		}
		open := opening(found, block)
		if open == nil {
			return "", errLayout
		}
		indent := strings.Repeat(step, strings.Count(block, "/")+1)
		return text[:open.end] + "\n" + indent + line + text[open.end:], nil
	}
}

// nginxSyntax: le direttive finiscono con ";", i blocchi annidati sono uniti da "/".
var nginxSyntax = syntax{scan: scanNginx, add: addToBlock(";", "    ")}

func scanNginx(text string) []directive {
	out, blocks := []directive{}, []string{}
	start := -1 // inizio della direttiva in corso
	statement := func(end int) (name string, value string, at int) {
		body := strings.TrimRight(text[start:end], " \t\r\n")
		name = body
		if space := strings.IndexAny(body, " \t\r\n"); space >= 0 {
			name = body[:space]
		}
		value = strings.TrimLeft(body[len(name):], " \t\r\n")
		return name, value, start + len(body) - len(value)
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		fresh := i == 0 || strings.IndexByte(" \t\r\n;{}", text[i-1]) >= 0
		switch {
		case c == '#' && fresh:
			for i+1 < len(text) && text[i+1] != '\n' {
				i++
			}
		case (c == '"' || c == '\'') && fresh:
			if start < 0 {
				start = i
			}
			for i++; i < len(text) && text[i] != c; i++ {
				if text[i] == '\\' {
					i++
				}
			}
		case c == '{' && i > 0 && text[i-1] == '$': // "${variabile}"
			for i < len(text) && text[i] != '}' {
				i++
			}
		case c == ';' && start >= 0:
			name, value, at := statement(i)
			out = append(out, directive{block: strings.Join(blocks, "/"), name: name, value: value, start: at, end: at + len(value)})
			start = -1
		case c == '{':
			name := ""
			if start >= 0 {
				name, _, _ = statement(i)
			}
			blocks, start = append(blocks, name), -1
			out = append(out, directive{block: strings.Join(blocks, "/"), start: i, end: i + 1})
		case c == '}':
			if len(blocks) > 0 {
				blocks = blocks[:len(blocks)-1]
			}
			start = -1
		case start < 0 && strings.IndexByte(" \t\r\n;", c) < 0:
			start = i
		}
	}
	return out
}

// litespeedSyntax: una direttiva per riga, blocchi tra graffe.
var litespeedSyntax = syntax{
	anyCase: true,
	scan: func(text string) []directive {
		out, blocks := []directive{}, []string{}
		eachLine(text, func(line string, at int) {
			if line == "" || line[0] == '#' {
				return
			}
			name, _, _ := strings.Cut(strings.ReplaceAll(line, "\t", " "), " ")
			switch {
			case line[0] == '}':
				if len(blocks) > 0 {
					blocks = blocks[:len(blocks)-1]
				}
			case strings.HasSuffix(line, "{"):
				blocks = append(blocks, strings.TrimSuffix(name, "{"))
				out = append(out, directive{block: strings.Join(blocks, "/"), start: at, end: at + len(line)})
			default:
				value, end := strings.TrimLeft(line[len(name):], " \t"), at+len(line)
				out = append(out, directive{block: strings.Join(blocks, "/"), name: name, value: value, start: end - len(value), end: end})
			}
		})
		return out
	},
	add: addToBlock("", "  "),
}

// yamlSyntax: i livelli si uniscono con "." e il nome è l'intero percorso, come
// "storage.wiredTiger.engineConfig.cacheSizeGB".
var yamlSyntax = syntax{scan: scanYAML, add: addYAML}

var yamlKey = regexp.MustCompile(`^([A-Za-z_][\w.]*):(?:[ \t]+|$)`)

func scanYAML(text string) []directive {
	type level struct {
		indent int
		path   string
	}
	out, levels := []directive{}, []level{}
	eachLine(text, func(line string, at int) {
		match := yamlKey.FindStringSubmatch(line)
		if match == nil {
			return
		}
		indent := at - (strings.LastIndexByte(text[:at], '\n') + 1)
		for len(levels) > 0 && levels[len(levels)-1].indent >= indent {
			levels = levels[:len(levels)-1]
		}
		path := match[1]
		if len(levels) > 0 {
			path = levels[len(levels)-1].path + "." + path
		}
		levels = append(levels, level{indent, path})
		value := uncommented(line[len(match[0]):], "#")
		start := at + len(match[0])
		out = append(out, directive{name: path, value: value, start: start, end: start + len(value), whole: at})
	})
	return out
}

func addYAML(text string, found []directive, _, name, value string) (string, error) {
	parts := strings.Split(name, ".")
	indentOf := func(d directive) int { return d.whole - (strings.LastIndexByte(text[:d.whole], '\n') + 1) }
	// il livello più interno che c'è già
	for depth := len(parts) - 1; depth >= 0; depth-- {
		at, indent := -1, 0
		if depth > 0 {
			parent := strings.Join(parts[:depth], ".")
			for _, d := range found {
				if d.name == parent {
					if d.value != "" {
						return "", errLayout
					}
					at, indent = d.whole, indentOf(d)+2
				} else if at >= 0 && strings.HasPrefix(d.name, parent+".") {
					indent = indentOf(d) // come le righe che ci sono
					break
				}
			}
			if at < 0 {
				continue
			}
		}
		lines := []string{}
		for i, part := range parts[depth:] {
			lines = append(lines, strings.Repeat(" ", indent+2*i)+part+":")
		}
		block := strings.Join(lines, "\n") + " " + value
		if at < 0 {
			return appended(text, block), nil
		}
		return insertAfterLine(text, at, block), nil
	}
	return "", errLayout
}
