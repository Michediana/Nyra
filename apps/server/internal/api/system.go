package api

import (
	"log"
	"net/http"

	"github.com/coder/websocket"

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
// sistema. È riservata agli admin e Accept rifiuta le altre origini.
func (s *server) terminal(w http.ResponseWriter, r *http.Request) {
	socket, err := websocket.Accept(w, r, nil)
	if err != nil {
		log.Printf("terminale: %v", err)
		return
	}
	defer socket.CloseNow()
	username := currentUser(r).Username
	log.Printf("terminale aperto da %s", username)
	if err := terminal.Serve(r.Context(), socket); err != nil {
		log.Printf("terminale: %v", err)
	}
	log.Printf("terminale chiuso da %s", username)
}
