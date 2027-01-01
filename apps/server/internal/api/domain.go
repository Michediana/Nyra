package api

import (
	"context"
	"errors"
	"log"
	"net/http"

	"nyra/server/internal/domain"
)

func (s *server) panelDomain(w http.ResponseWriter, r *http.Request) {
	status, err := s.domain.Status(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, status)
}

// setPanelDomain risponde quando il certificato c'è, di solito dopo pochi
// secondi. Un dominio vuoto lo toglie.
func (s *server) setPanelDomain(w http.ResponseWriter, r *http.Request) {
	body, ok := readStrings(w, r, "domain")
	if !ok {
		return
	}
	// chiudere la pagina non deve lasciare la verifica a metà
	ctx := context.WithoutCancel(r.Context())
	var err error
	if body["domain"] == "" {
		err = s.domain.Remove(ctx)
	} else {
		err = s.domain.Set(ctx, body["domain"])
	}
	if errors.Is(err, domain.ErrBusy) {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		log.Printf("dominio del pannello: %v", err)
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.panelDomain(w, r)
}
