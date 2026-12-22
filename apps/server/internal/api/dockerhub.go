package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const hubURL = "https://hub.docker.com/v2/"

// "nginx" (ufficiale) o "utente/repo"
var hubRepository = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*(/[a-zA-Z0-9][a-zA-Z0-9_.-]*)?$`)

// fetchHub interroga il Docker Hub, che il browser non può chiamare da solo (CORS).
func fetchHub(ctx context.Context, path string, query url.Values, into any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, hubURL+path+"?"+query.Encode(), nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return errors.New("Docker Hub non raggiungibile")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("Docker Hub ha risposto HTTP %d", response.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(into); err != nil {
		return errors.New("risposta di Docker Hub non valida")
	}
	return nil
}

func (s *server) hubSearch(w http.ResponseWriter, r *http.Request) {
	text := strings.TrimSpace(r.URL.Query().Get("q"))
	if text == "" || utf8.RuneCountInString(text) > 128 {
		fail(w, http.StatusBadRequest, "ricerca non valida")
		return
	}
	var found struct {
		Results []struct {
			Name        string `json:"repo_name"`
			Description string `json:"short_description"`
			Stars       int64  `json:"star_count"`
			Pulls       int64  `json:"pull_count"`
			Official    bool   `json:"is_official"`
		} `json:"results"`
	}
	if err := fetchHub(r.Context(), "search/repositories",
		url.Values{"query": {text}, "page_size": {"25"}}, &found); err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	type image struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Stars       int64  `json:"stars"`
		Pulls       int64  `json:"pulls"`
		Official    bool   `json:"official"`
	}
	images := []image{}
	for _, item := range found.Results {
		if item.Name != "" {
			images = append(images, image(item))
		}
	}
	reply(w, map[string]any{"results": images})
}

func (s *server) hubTags(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	filter := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(name) > 255 || !hubRepository.MatchString(name) || utf8.RuneCountInString(filter) > 128 {
		fail(w, http.StatusBadRequest, "immagine non valida")
		return
	}
	if !strings.Contains(name, "/") {
		name = "library/" + name // namespace implicito delle immagini ufficiali
	}
	query := url.Values{"page_size": {"50"}}
	if filter != "" {
		// il filtro lo applica il Docker Hub, quindi trova anche i tag oltre la prima pagina
		query.Set("name", filter)
	}
	var found struct {
		Results []struct {
			Name string `json:"name"`
		} `json:"results"`
	}
	if err := fetchHub(r.Context(), "repositories/"+name+"/tags", query, &found); err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	tags := []string{}
	for _, tag := range found.Results {
		// "sha256-<digest>.sig" sono firme cosign, non versioni scaricabili
		if tag.Name != "" && !strings.HasPrefix(tag.Name, "sha256-") {
			tags = append(tags, tag.Name)
		}
	}
	reply(w, map[string]any{"tags": tags})
}
