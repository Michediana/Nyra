package stack

import (
	"fmt"
	"strings"

	"nyra/agent/internal/system"
)

func logrotateFile(p paths) string { return "/etc/logrotate.d/" + p.runtimeName() }

// rotateLogs affida i log dell'istanza a logrotate. copytruncate evita di
// dover avvisare ogni programma: tutti scrivono in coda al file.
func rotateLogs(app *recipe, p paths) error {
	if app.rotatesLogs {
		return nil
	}
	files := []string{p.logs() + "/*.log"}
	if app == recipeByID("nginx") {
		files = append(files, system.SitesRoot()+"/*/logs/*.log")
	}
	return system.WriteAtomic(logrotateFile(p), fmt.Appendf(nil, `# Creato da Nyra: viene riscritto a ogni installazione.
%s {
    su %[2]s %[2]s
    daily
    rotate 14
    compress
    missingok
    notifempty
    copytruncate
}
`, strings.Join(files, " "), logsOwner(app, p)), 0o644)
}

// logsOwner: i programmi che partono da root aprono i log prima di cambiare
// utente, quindi la cartella può restare chiusa anche a loro.
func logsOwner(app *recipe, p paths) string {
	if app.rootLogs {
		return "root"
	}
	return p.user()
}
