package sites

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"nyra/agent/internal/protocol"
	"nyra/agent/internal/stack"
	"nyra/agent/internal/system"
)

// Terminal è una shell aperta nella cartella di un sito, con l'utente del sito
// e le stesse protezioni degli script di deploy.
type Terminal struct {
	control *os.File
	cmd     *exec.Cmd
	unit    string
}

// OpenTerminal avvia la shell. Chi la chiama deve poi usare Serve.
func OpenTerminal(request *protocol.Request) (any, error) {
	r := readRecord(request.Operation.Payload.String("domain"))
	if r == nil {
		return nil, errNotFound
	}
	if r.Kind == "proxy" {
		return nil, errors.New("un sito proxy non ha una cartella")
	}
	if r.User == "" || stack.Simulated() {
		return nil, errors.New("serve l'nginx installato dall'App Store di Nyra")
	}
	if err := r.prepareTools(); err != nil {
		return nil, err
	}
	rc := fmt.Sprintf(`# Creato da Nyra: viene riscritto dal pannello.
[ ! -r /etc/bash.bashrc ] || . /etc/bash.bashrc
PS1='%s:\w\$ '
[ ! -r ~/.bashrc ] || . ~/.bashrc
`, r.Domain)
	if err := system.WriteAtomic(filepath.Join(cliDir(r.User), "bashrc"), []byte(rc), 0o644); err != nil {
		return nil, err
	}
	uid, _, err := ids(r.User)
	if err != nil {
		return nil, err
	}

	control, tty, err := openPTY()
	if err != nil {
		return nil, err
	}
	defer tty.Close()
	// tmux, ssh e simili lo riaprono dal percorso
	if err := errors.Join(tty.Chown(uid, -1), resizePTY(control, 80, 24)); err != nil {
		control.Close()
		return nil, err
	}
	unit := r.gitUnit()
	unit.name, unit.description = gitUnitName(), "Terminale di "+r.Domain+" (Nyra)"
	unit.folder, unit.tools = r.Root, cliDir(r.User)
	unit.env = []string{"TERM=xterm-256color"}
	// aprendolo systemd diventa il terminale di controllo: senza, non funzionano
	// Ctrl+C e i processi in background
	cmd := exec.Command("systemd-run", append(unit.arguments(),
		"--property=StandardInput=tty", "--property=StandardOutput=tty", "--property=StandardError=tty",
		"--property=TTYPath="+tty.Name(),
		"--property=KillSignal=SIGHUP", // una bash interattiva ignora SIGTERM
		"/bin/bash", "--rcfile", system.Home()+"/cli/bashrc", "-i")...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	if err := cmd.Start(); err != nil {
		control.Close()
		return nil, err
	}
	return &Terminal{control, cmd, unit.name}, nil
}

// Close chiude la shell e tutto ciò che ha avviato.
func (t *Terminal) Close() {
	systemctl("stop", t.unit) // se è già finita non c'è più: l'errore non conta
	t.control.Close()         // e se non era ancora partita, qui perde il terminale
	t.cmd.Wait()
}

// Serve collega la shell alla connessione e ritorna quando una delle due
// finisce. In ingresso arrivano frame JSON, in uscita vanno i byte così come sono.
func (t *Terminal) Serve(input io.Reader, output io.WriteCloser) {
	go func() {
		// chiudendo la connessione finisce anche la copia qui sotto
		defer t.control.SetReadDeadline(time.Now())
		for {
			frame, err := protocol.ReadFrame(input)
			if err != nil {
				return
			}
			t.receive(frame)
		}
	}()
	io.Copy(output, t.control)
	output.Close()
	t.Close()
}

func (t *Terminal) receive(frame []byte) {
	var message struct {
		Type string `json:"type"`
		Data string `json:"data"`
		Cols int    `json:"cols"`
		Rows int    `json:"rows"`
	}
	if json.Unmarshal(frame, &message) != nil {
		return
	}
	switch message.Type {
	case "input":
		// un programma che non legge non deve impedire di accorgersi della chiusura
		t.control.SetWriteDeadline(time.Now().Add(5 * time.Second))
		t.control.WriteString(message.Data)
	case "resize":
		if message.Cols >= 1 && message.Cols <= 500 && message.Rows >= 1 && message.Rows <= 300 {
			if err := resizePTY(t.control, message.Cols, message.Rows); err != nil {
				log.Printf("terminal resize: %v", err)
			}
		}
	}
}
