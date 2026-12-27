package api

import (
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
)

func init() {
	// su Windows i tipi predefiniti arrivano dal registro, che può averli sbagliati
	for extension, kind := range map[string]string{
		".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8",
		".svg": "image/svg+xml", ".woff2": "font/woff2", ".ttf": "font/ttf", ".json": "application/json",
	} {
		mime.AddExtensionType(extension, kind)
	}
}

// webApp serve i file della SPA. I percorsi senza un file sono pagine gestite
// dal router nel browser e ricevono index.html.
func webApp(dir string) http.Handler {
	files := os.DirFS(dir)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			fail(w, http.StatusMethodNotAllowed, "metodo non ammesso")
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if info, err := fs.Stat(files, name); name == "" || err != nil || info.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				// file di una versione precedente: index.html al suo posto confonderebbe il browser
				http.NotFound(w, r)
				return
			}
			name = "index.html"
		}
		if strings.HasPrefix(name, "assets/") {
			// il nome contiene l'hash del contenuto
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		w.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(name)))

		// i .gz li prepara la build: comprimere al volo costerebbe CPU e memoria
		w.Header().Add("Vary", "Accept-Encoding")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			if _, err := fs.Stat(files, name+".gz"); err == nil {
				w.Header().Set("Content-Encoding", "gzip")
				name += ".gz"
			}
		}
		file, err := os.Open(dir + "/" + name)
		if err != nil {
			w.Header().Del("Content-Encoding")
			http.Error(w, "Interfaccia non compilata: esegui `npm run build`.", http.StatusNotFound)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			internalError(w, r, err)
			return
		}
		http.ServeContent(w, r, "", info.ModTime(), file)
	})
}
