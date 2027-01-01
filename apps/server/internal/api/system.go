package api

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/coder/websocket"

	"nyra/server/internal/agentclient"
	"nyra/server/internal/sysinfo"
	"nyra/server/internal/terminal"
)

func (s *server) metrics(w http.ResponseWriter, r *http.Request) {
	metrics, err := sysinfo.ReadMetrics()
	if err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, metrics)
}

func (s *server) processes(w http.ResponseWriter, r *http.Request) {
	processes, err := sysinfo.ListProcesses()
	if err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string]any{"processes": processes})
}

// terminal: la shell non è privilegiata, ma resta un accesso arbitrario al
// sistema. È riservata agli admin e Accept rifiuta le altre origini. Con un
// dominio la apre l'agent, nella cartella del sito e con il suo utente: quello
// del server non può entrarci.
func (s *server) terminal(w http.ResponseWriter, r *http.Request) {
	socket, err := websocket.Accept(w, r, nil)
	if err != nil {
		log.Printf("terminale: %v", err)
		return
	}
	defer socket.CloseNow()
	username := currentUser(r).Username
	ctx, cancel := s.whileSignedIn(r)
	defer cancel()
	if domain := r.URL.Query().Get("domain"); domain != "" {
		session, err := agentclient.OpenSession(r.Context(), identity(r), "site.terminal", map[string]any{"domain": domain})
		if err != nil {
			log.Printf("terminale di %q: %v", domain, err)
			message := "il system agent non risponde"
			if refused := (*agentclient.OperationError)(nil); errors.As(err, &refused) {
				message = refused.Message
			}
			// il browser non può leggere una risposta HTTP a un WebSocket: l'errore va nel terminale
			socket.Write(r.Context(), websocket.MessageText, []byte("\x1b[31m"+strings.ReplaceAll(message, "\n", "\r\n")+"\x1b[0m\r\n"))
			socket.Close(websocket.StatusNormalClosure, "")
			return
		}
		log.Printf("terminale di %s aperto da %s", domain, username)
		terminal.Relay(ctx, socket, session)
		log.Printf("terminale di %s chiuso da %s", domain, username)
		return
	}
	log.Printf("terminale aperto da %s", username)
	if err := terminal.Serve(ctx, socket); err != nil {
		log.Printf("terminale: %v", err)
	}
	log.Printf("terminale chiuso da %s", username)
}
