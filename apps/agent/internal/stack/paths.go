package stack

import (
	"cmp"
	"path/filepath"

	"nyra/agent/internal/system"
)

// paths sono i percorsi di un'istanza. series è vuota per le app con una sola
// versione: /nyra/etc/nginx invece di /nyra/etc/mariadb/11.4.
type paths struct {
	app, series string
	port        int
	account     string
}

func (p paths) folder(area string) string {
	return filepath.Join(system.Home(), area, p.app, p.series)
}

func (p paths) server() string                { return p.folder("server") }
func (p paths) release(version string) string { return filepath.Join(p.server(), version) }
func (p paths) current() string               { return filepath.Join(p.server(), "current") }

// previous è il programma appena sostituito da uno della stessa versione.
func (p paths) previous() string { return p.release(".previous") }
func (p paths) data() string     { return p.folder("data") }

// dataCopy contiene i dati com'erano prima di un aggiornamento, finché non riesce.
func (p paths) dataCopy() string { return p.data() + ".before-upgrade" }

func (p paths) logs() string              { return p.folder("logs") }
func (p paths) etc() string               { return p.folder("etc") }
func (p paths) config(name string) string { return filepath.Join(p.etc(), name) }
func (p paths) record() string            { return p.config("instance.json") }

func (p paths) user() string { return cmp.Or(p.account, "nyra-"+p.app) }

func (p paths) service() string {
	if p.series == "" {
		return "nyra-" + p.app + ".service"
	}
	return "nyra-" + p.app + "@" + p.series + ".service"
}

func (p paths) unit() string { return "/etc/systemd/system/" + p.service() }

func (p paths) runtimeName() string {
	if p.series == "" {
		return "nyra-" + p.app
	}
	return "nyra-" + p.app + "-" + p.series
}

func (p paths) runtime() string { return "/run/" + p.runtimeName() }
func (p paths) socket() string  { return p.runtime() + "/" + p.app + ".sock" }

func place(app *recipe, series string, port int) paths {
	if app.Single {
		series = ""
	}
	return paths{app.ID, series, port, app.account}
}

func pathsOf(i Instance) paths { return place(recipeByID(i.App), i.Series, i.Port) }

// Client e Socket servono a chi interroga un database dell'istanza.
func (i Instance) Client(name string) string {
	return filepath.Join(pathsOf(i).current(), "usr/bin", name)
}
func (i Instance) Socket() string { return pathsOf(i).socket() }
