package sites

import "regexp"

// Load è ciò che un sito può chiedere alla RAM del server.
type Load struct {
	Domain string
	// App è quella che esegue il codice: php, lsphp, frankenphp o node
	App, Series string
	// Service è quello del solo sito, vuoto con PHP-FPM che è in comune
	Service   string
	Processes int
	// MemoryLimit è come sta scritto ("256M"), vuoto se vale quello del php.ini;
	// per Node.js è quello di tutta l'app, vuoto se non c'è
	MemoryLimit string
}

var memoryLimit = regexp.MustCompile(`(?m)^memory_limit = (.*)$`)

// Loads elenca i siti accesi che eseguono codice. Non prende il blocco dei siti:
// un deploy lungo non deve fermare chi guarda la memoria.
func Loads() []Load {
	out := []Load{}
	if !currentFrontend().managed {
		return out
	}
	for _, r := range records() {
		if !isEnabled(r.Domain) {
			continue
		}
		if load := r.load(); load != nil {
			out = append(out, *load)
		}
	}
	return out
}

// load è nil se il sito non esegue codice.
func (r *record) load() *Load {
	switch {
	case r.runsApp() && r.NodeVersion != nil:
		return &Load{Domain: r.Domain, App: "node", Series: *r.NodeVersion, Service: r.service(), MemoryLimit: r.memoryLimit()}
	case r.Kind == "php" && r.PHPVersion != nil:
		load := &Load{Domain: r.Domain, App: r.phpApp(), Series: *r.PHPVersion, Processes: r.phpProcesses()}
		if load.App != "php" {
			load.Service = phpService{r, load.App}.name() + ".service"
		}
		// comprese le direttive scritte a mano, se si capiscono
		if options, err := r.phpOptions(); err == nil {
			load.Processes = options.processes
			if match := memoryLimit.FindStringSubmatch(options.ini.String()); match != nil {
				load.MemoryLimit = match[1]
			}
		}
		return load
	}
	return nil
}

// MemoryLimitMB legge "256M"; nil se è senza limite.
func MemoryLimitMB(value string) *int { return megabytes(value) }
