// Package packages installa e controlla le applicazioni del catalogo (App
// Store) con il gestore pacchetti della piattaforma.
package packages

import (
	_ "embed"
	"encoding/json"
)

// Generato da catalog.ts: `pnpm --filter @nyra/protocol schema`.
//
//go:embed catalog.json
var catalogJSON []byte

// App è una voce del catalogo. ServiceName è nil se non ha un servizio.
type App struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Family      string  `json:"family"`
	Category    string  `json:"category"`
	ServiceName *string `json:"serviceName"`
}

var Catalog = func() (apps []App) {
	if err := json.Unmarshal(catalogJSON, &apps); err != nil {
		panic(err)
	}
	return apps
}()

func findApp(id string) App {
	for _, app := range Catalog {
		if app.ID == id {
			return app
		}
	}
	return App{ID: id}
}
