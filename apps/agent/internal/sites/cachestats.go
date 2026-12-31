package sites

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"nyra/agent/internal/protocol"
)

// Quanto lavora la cache di nginx. Nei siti che la usano ogni riga del log degli
// accessi finisce con com'è andata: da lì si contano le pagine, senza i file e senza
// ciò a cui nginx risponde da solo, come i redirect e i blocchi del WAF.

// cacheLogFields segue la durata: esito, richiesta ammessa, visitatore anonimo,
// risposta non salvabile e, per ultimo perché può contenere spazi, lo stato del sito.
func cacheLogFields(domain string) string {
	id := siteHash(domain)
	return " $upstream_cache_status:$nyra_plain_" + id + ":$nyra_anonymous_" + id + ":$nyra_refused_" + id + ":$upstream_status"
}

// cacheCounts sono le pagine per esito; i nomi corti sono quelli di stats.jsonl.
type cacheCounts struct {
	Hit       int     `json:"h,omitempty"`
	Stale     int     `json:"s,omitempty"` // tra le Hit, quelle scadute: il sito è in errore o la copia si sta aggiornando
	Miss      int     `json:"m,omitempty"` // non c'era o era scaduta
	Refused   int     `json:"r,omitempty"` // il sito non la lascia salvare
	Visitor   int     `json:"v,omitempty"` // il visitatore ha un cookie
	Uncovered int     `json:"u,omitempty"` // nessuna regola, o esclusa
	Other     int     `json:"o,omitempty"` // moduli, script, accessi
	HitMillis float64 `json:"hm,omitempty"`
	// SiteMillis riguarda Miss e Refused, le stesse pagine che la cache può servire
	SiteMillis float64 `json:"sm,omitempty"`
}

func (c *cacheCounts) merge(other cacheCounts) {
	c.Hit, c.Stale, c.Miss, c.Refused = c.Hit+other.Hit, c.Stale+other.Stale, c.Miss+other.Miss, c.Refused+other.Refused
	c.Visitor, c.Uncovered, c.Other = c.Visitor+other.Visitor, c.Uncovered+other.Uncovered, c.Other+other.Other
	c.HitMillis, c.SiteMillis = c.HitMillis+other.HitMillis, c.SiteMillis+other.SiteMillis
}

func (c cacheCounts) total() int {
	return c.Hit + c.Miss + c.Refused + c.Visitor + c.Uncovered + c.Other
}

func (c *cacheCounts) add(h hit) {
	fields := strings.SplitN(h.cache, ":", 5)
	if len(fields) != 5 || !h.isPage() {
		return
	}
	status, plain, anonymous, refused, upstream := fields[0], fields[1] == "1", fields[2] == "1", fields[3] == "1", fields[4]
	millis := max(0, h.millis)
	switch status {
	case "HIT", "STALE", "UPDATING":
		c.Hit++
		c.HitMillis += millis
		if status != "HIT" {
			c.Stale++
		}
	case "MISS", "EXPIRED":
		if refused || h.status != 200 {
			c.Refused++
		} else {
			c.Miss++
		}
		c.SiteMillis += millis
	default:
		switch {
		case upstream == "-" || h.status == 101: // non è arrivata al sito, o è un WebSocket
		case !plain:
			c.Other++
		case !anonymous:
			c.Visitor++
		default:
			c.Uncovered++
		}
	}
}

type cachePoint struct {
	At     int64 `json:"at"`
	Cached int   `json:"cached"`
	Site   int   `json:"site"`
}

// cacheHistory somma le righe dell'intervallo; i punti cominciano da quando la cache
// ha contato qualcosa.
func cacheHistory(file io.Reader, current statsLine, now, window, step int64) (cacheCounts, []cachePoint, error) {
	total, points := cacheCounts{}, []cachePoint{}
	from := (now - window) / step * step
	groups, first := map[int64]*cacheCounts{}, int64(0)
	add := func(l statsLine) {
		if l.At < from || l.Cache == (cacheCounts{}) {
			return
		}
		at := l.At / step * step
		if first == 0 || at < first {
			first = at
		}
		if groups[at] == nil {
			groups[at] = &cacheCounts{}
		}
		groups[at].merge(l.Cache)
		total.merge(l.Cache)
	}
	var err error
	if file != nil {
		lines := bufio.NewScanner(file)
		for lines.Scan() {
			var l statsLine
			if json.Unmarshal(lines.Bytes(), &l) == nil {
				add(l)
			}
		}
		err = lines.Err()
	}
	add(current)
	if first == 0 {
		return total, points, err
	}
	for at := first; at <= now; at += step {
		if at+step > now && len(points) > 0 {
			break // è ancora in corso: sembrerebbe un crollo
		}
		point := cachePoint{At: at}
		if g := groups[at]; g != nil {
			point.Cached, point.Site = g.Hit, g.total()-g.Hit
		}
		points = append(points, point)
	}
	return total, points, err
}

func CacheStats(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	r := readRecord(payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	stats.Lock()
	s := stateOf(r)
	err := s.read(r) // anche ciò che è appena successo
	current := s.line
	stats.Unlock()
	if err != nil {
		return nil, err
	}
	var content io.Reader
	file, err := os.Open(r.statsFile())
	if err == nil {
		defer file.Close()
		content = file
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	span := statsRanges[payload.String("range")]
	total, points, err := cacheHistory(content, current, time.Now().Unix(), span[0], span[1])
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"step": span[1], "points": points,
		"hit": total.Hit, "stale": total.Stale, "miss": total.Miss, "refused": total.Refused,
		"visitor": total.Visitor, "uncovered": total.Uncovered, "other": total.Other,
		"hitMs": average(total.HitMillis, total.Hit), "siteMs": average(total.SiteMillis, total.Miss+total.Refused),
	}, nil
}
