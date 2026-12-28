package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"nyra/server/internal/store"
)

const maxFavorites = 200

// I preferiti del file manager sono personali e valgono su ogni browser. Sono
// solo collegamenti: ciò che si può aprire lo decide sempre l'agent.
func (s *server) favorites(w http.ResponseWriter, r *http.Request) {
	favorites, err := s.store.Favorites(r.Context(), currentUser(r).ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string]any{"favorites": favorites})
}

// setFavorites riceve sempre l'elenco completo, nell'ordine voluto.
func (s *server) setFavorites(w http.ResponseWriter, r *http.Request) {
	object, ok := readObject(w, r, defaultBodyLimit)
	if !ok {
		return
	}
	var favorites []store.Favorite
	if json.Unmarshal(object["favorites"], &favorites) != nil || favorites == nil {
		fail(w, http.StatusBadRequest, "elenco dei preferiti non valido")
		return
	}
	if len(favorites) > maxFavorites {
		fail(w, http.StatusBadRequest, "troppi preferiti: il massimo è 200")
		return
	}
	seen := map[string]bool{}
	for i := range favorites {
		f := &favorites[i]
		f.Name = strings.TrimSpace(f.Name)
		if !strings.HasPrefix(f.Path, "/") || len(f.Path) > 4096 || f.Name == "" || utf8.RuneCountInString(f.Name) > 100 ||
			f.Type != "directory" && f.Type != "file" || seen[f.Path] {
			fail(w, http.StatusBadRequest, "preferito non valido: il nome deve avere da 1 a 100 caratteri")
			return
		}
		seen[f.Path] = true
	}
	if err := s.store.SetFavorites(r.Context(), currentUser(r).ID, favorites); err != nil {
		internalError(w, r, err)
		return
	}
	reply(w, map[string]bool{"ok": true})
}
