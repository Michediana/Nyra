package stack

import (
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"io"
	"regexp"
	"runtime"
	"strings"
)

const maxPackagesBytes = 128 << 20

// published è un pacchetto elencato da un repository apt.
type published struct{ name, version string }

// index legge i pacchetti di un repository apt, nessuno se non serve questa
// distribuzione. Serve solo a sapere quali versioni proporre: la firma la
// verifica apt quando si installa.
func index(from source, codename string) ([]published, error) {
	if from.rpm {
		list, err := rpmIndex(from)
		out := []published{}
		for _, item := range list {
			out = append(out, published{item.name, item.full()})
		}
		return out, err
	}
	list := from.url + "/dists/" + codename + "/" + from.component + "/binary-" + runtime.GOARCH + "/Packages"
	body, err := fetch(list + ".gz")
	var reader io.Reader
	if err == nil {
		reader, err = gzip.NewReader(bytes.NewReader(body))
	} else if errors.Is(err, errNotFound) { // l'archivio di PostgreSQL ha solo bzip2
		body, err = fetch(list + ".bz2")
		if errors.Is(err, errNotFound) {
			return nil, nil
		}
		reader = bzip2.NewReader(bytes.NewReader(body))
	}
	if err != nil {
		return nil, err
	}
	var out []published
	var name string
	lines := bufio.NewScanner(io.LimitReader(reader, maxPackagesBytes))
	lines.Buffer(nil, 1<<20) // alcune righe di dipendenze sono molto lunghe
	for lines.Scan() {
		if value, ok := strings.CutPrefix(lines.Text(), "Package: "); ok {
			name = value
		} else if value, ok := strings.CutPrefix(lines.Text(), "Version: "); ok {
			out = append(out, published{name, value})
		}
	}
	return out, lines.Err()
}

// upstream è la versione del programma dentro quella del pacchetto:
// "1.30.9-1~noble" è la 1.30.9. Le versioni di prova ("8.6.0~rc1-1") no.
var upstream = regexp.MustCompile(`^(?:\d+:)?(\d{1,4}(?:\.\d{1,4}){2})-`)

// releases ricava le versioni del pacchetto chiamato name, o di tutti se è vuoto. Di una versione
// ripubblicata resta l'ultima revisione.
func releases(list []published, from source, name string) []Version {
	found := map[string]Version{}
	for _, item := range list {
		match := upstream.FindStringSubmatch(item.version)
		if name != "" && item.name != name || match == nil || item.version < found[match[1]].source.pin {
			continue
		}
		from.pin = item.version
		found[match[1]] = Version{Version: match[1], Series: seriesOf(match[1]), Support: "stable", source: from}
	}
	out := []Version{}
	for _, version := range found {
		out = append(out, version)
	}
	return out
}
