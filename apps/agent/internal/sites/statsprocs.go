package sites

import (
	"bytes"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"nyra/agent/internal/system"
)

// usage è ciò che usano i processi di un sito.
type usage struct {
	cpu    time.Duration // contatore che sale sempre
	memory int64         // solo quella propria: i file e OPcache sono in comune
	php    int           // processi di PHP-FPM o LSPHP che stanno eseguendo una pagina
}

// processUsage misura i processi per utente: ogni sito ha il suo, e così contano
// anche cron, code, SSH e Apache. Un processo più breve dell'intervallo tra due
// letture può sfuggire.
type processUsage struct {
	supported bool
	at        time.Time
	seen      map[int]process
	users     map[int]usage
}

type process struct {
	started string // distingue un pid riusato
	cpu     time.Duration
}

func (p *processUsage) of(uid int) usage { return p.users[uid] }

// userTick è USER_HZ, 100 su tutte le architetture supportate.
const userTick = time.Second / 100

func (p *processUsage) scan(users map[int]bool, now time.Time) {
	if now.Sub(p.at) < 500*time.Millisecond {
		return
	}
	dir, err := os.Open("/proc")
	if err != nil {
		return // non è Linux
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	if err != nil {
		return
	}
	first := !p.supported
	p.supported, p.at = true, now
	seen, totals := map[int]process{}, map[int]usage{}
	for uid := range users {
		totals[uid] = usage{cpu: p.users[uid].cpu}
	}
	for _, name := range names {
		pid, err := strconv.Atoi(name)
		if err != nil {
			continue
		}
		info, err := os.Stat("/proc/" + name)
		if err != nil {
			continue
		}
		uid, _, ok := system.Owner(info)
		if !ok || !users[uid] {
			continue
		}
		current, private, php, ok := readProcess("/proc/" + name)
		if !ok {
			continue // è finito nel frattempo
		}
		total := totals[uid]
		previous, known := p.seen[pid]
		switch {
		case known && previous.started == current.started:
			total.cpu += max(0, current.cpu-previous.cpu)
		case !first: // è nato dopo l'ultima lettura
			total.cpu += current.cpu
		}
		total.memory += private
		if php {
			total.php++
		}
		seen[pid], totals[uid] = current, total
	}
	p.seen, p.users = seen, totals
}

func readProcess(dir string) (p process, private int64, php, ok bool) {
	stat, err := os.ReadFile(dir + "/stat")
	if err != nil {
		return p, 0, false, false
	}
	memory, err := os.ReadFile(dir + "/statm")
	if err != nil {
		return p, 0, false, false
	}
	// il nome è tra parentesi e può contenerne altre: si taglia sull'ultima
	open, end := bytes.IndexByte(stat, '('), bytes.LastIndexByte(stat, ')')
	if open < 0 || end < open {
		return p, 0, false, false
	}
	name, fields, pages := string(stat[open+1:end]), strings.Fields(string(stat[end+1:])), strings.Fields(string(memory))
	if len(fields) < 20 || len(pages) < 3 {
		return p, 0, false, false
	}
	number := func(text string) int64 {
		value, _ := strconv.ParseInt(text, 10, 64)
		return value
	}
	p = process{started: fields[19], cpu: time.Duration(number(fields[11])+number(fields[12])) * userTick}
	private = max(0, number(pages[1])-number(pages[2])) * int64(os.Getpagesize())
	// il primo LSPHP, figlio di systemd, avvia gli altri e non esegue pagine
	if fpm := strings.HasPrefix(name, "php-fpm"); fpm || name == "lsphp" && fields[1] != "1" {
		call, err := os.ReadFile(dir + "/syscall")
		if err != nil {
			php = fields[0] != "S"
		} else {
			php = !waitsForRequest(fpm, string(call))
		}
	}
	return p, private, php, true
}

// waitsForRequest dice se un processo di PHP è libero, dalla chiamata di sistema
// in cui è fermo: PHP-FPM aspetta la prossima richiesta in accept, LSPHP in
// select. Chi aspetta un database o un altro sito è in poll o in una lettura, e
// conta come occupato. Una pagina ferma in stream_select sotto LSPHP sembra
// libera: è raro, e al massimo manca un avviso.
func waitsForRequest(fpm bool, call string) bool {
	number, _, _ := strings.Cut(strings.TrimSpace(call), " ")
	calls := map[string][2][]string{ // LSPHP, PHP-FPM
		"amd64": {{"23", "270"}, {"43", "288"}},
		"arm64": {{"72"}, {"202", "242"}},
	}[runtime.GOARCH]
	if fpm {
		return slices.Contains(calls[1], number)
	}
	return slices.Contains(calls[0], number)
}
