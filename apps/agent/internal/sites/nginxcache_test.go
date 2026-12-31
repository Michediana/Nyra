package sites

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/fcgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestNginxCache usa un nginx vero, da solo e senza root: NYRA_TEST_NGINX è il suo
// binario. Prova i due modi in cui nginx passa le pagine: FastCGI e proxy.
func TestNginxCache(t *testing.T) {
	binary := os.Getenv("NYRA_TEST_NGINX")
	if binary == "" {
		t.Skip("set NYRA_TEST_NGINX to an nginx binary")
	}
	for i, module := range []string{"fastcgi", "proxy"} {
		t.Run(module, func(t *testing.T) { testNginxCache(t, binary, module, 18090+i) })
	}
}

func testNginxCache(t *testing.T, binary, module string, port int) {
	var served atomic.Int64
	var broken, slow atomic.Bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		n := served.Add(1)
		if slow.Load() {
			time.Sleep(300 * time.Millisecond)
		}
		if broken.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		switch q.URL.Path {
		case "/blog/cookie":
			w.Header().Set("Set-Cookie", "id=1")
		case "/blog/private":
			w.Header().Set("Cache-Control", "private")
		case "/blog/no-store":
			w.Header().Set("Cache-Control", "no-store")
		case "/blog/vary":
			w.Header().Set("Vary", "Accept-Language")
		case "/blog/missing":
			w.WriteHeader(http.StatusNotFound)
		}
		if q.URL.Path == "/blog/uri" {
			fmt.Fprint(w, q.URL.RequestURI())
			return
		}
		fmt.Fprintf(w, "%d %s", n, q.Header.Get("Accept-Language"))
	})

	dir := t.TempDir()
	r := &record{Domain: "a.test", Kind: "proxy", Engine: "nginx", User: "site-a", Cache: true, BrowserCache: true, CacheRules: &cacheRules{
		Enabled: true, Exclude: []string{"/blog/admin*", "/blog/è*"}, Cookies: []string{"tema"},
		Paths: []cachePath{{"/", 600, false}, {"/blog/*", 600, true}, {"/veloce", 1, false}, {"/noquery/*", 600, false}}}}
	var pass string
	if module == "fastcgi" {
		r.Kind = "php"
		listener, err := net.Listen("unix", filepath.Join(dir, "fpm.sock"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { listener.Close() })
		go fcgi.Serve(listener, handler)
		pass = "        fastcgi_pass unix:" + filepath.Join(dir, "fpm.sock") + ";\n"
		for _, item := range []string{"REQUEST_METHOD $request_method", "REQUEST_URI $request_uri", "SERVER_PROTOCOL $server_protocol", "HTTP_HOST $host", "QUERY_STRING $query_string"} {
			pass += "        fastcgi_param " + item + ";\n"
		}
	} else {
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		pass = "        proxy_pass " + server.URL + ";\n"
	}
	folder := filepath.Join(dir, "cache")
	cache := r.nginxCacheText(folder, pass)
	static, expires := r.browserCacheConf()
	if (static == "") != (r.Kind == "proxy") {
		t.Errorf("unexpected browser cache for %s: %q", r.Kind, static)
	}
	www := filepath.Join(dir, "www")
	os.MkdirAll(www, 0o755)
	for _, name := range []string{"a.css", "a.png", "app.3f2a9c1b.js", "index-DiwrgT4a.js", "my-carousel.js", "foto-20261231.jpg", "listino.pdf"} {
		os.WriteFile(filepath.Join(www, name), []byte("file"), 0o644)
	}
	location := "    location / {\n"
	if module == "fastcgi" {
		location = "    location / {\n        try_files $uri /index.php;\n    }\n    location ~ \\.php$ {\n"
	}
	format, definition := r.logFormat(cacheLogFields(r.Domain))
	text := fmt.Sprintf(`pid %[1]s/nginx.pid;
error_log %[1]s/error.log;
events {}
http {
    client_body_temp_path %[1]s/t1; proxy_temp_path %[1]s/t2; fastcgi_temp_path %[1]s/t3; uwsgi_temp_path %[1]s/t4; scgi_temp_path %[1]s/t5;
%[2]s%[9]s    access_log %[1]s/access.log %[10]s;
server {
    listen 127.0.0.1:%[3]d;
    add_header X-Custom kept;
    error_page 404 500 /error.txt;
%[4]s    root %[1]s/www;
%[8]s%[5]s%[6]s    }
%[7]s}
}
`, dir, cache.outside+static, port, cache.inside+expires, cache.gate, pass, cache.pages, location, definition, format)
	conf := filepath.Join(dir, "nginx.conf")
	if err := os.WriteFile(conf, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		out, err := exec.Command(binary, append([]string{"-e", filepath.Join(dir, "error.log"), "-c", conf}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s\n%s", out, text)
		}
		return string(out)
	}
	run("-t")
	run()
	t.Cleanup(func() { run("-s", "stop"); time.Sleep(200 * time.Millisecond) })
	time.Sleep(300 * time.Millisecond)

	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DisableCompression: true}}
	address := fmt.Sprintf("127.0.0.1:%d", port)
	ask := func(method, path string, headers ...string) (int, string, http.Header) {
		request, _ := http.NewRequest(method, "http://"+address, nil)
		request.URL = &url.URL{Scheme: "http", Host: address, Opaque: path}
		for i := 0; i < len(headers); i += 2 {
			request.Header.Set(headers[i], headers[i+1])
		}
		response, err := client.Do(request)
		if err != nil {
			t.Errorf("%s %s: %v", method, path, err)
			return 0, "", http.Header{}
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		return response.StatusCode, string(body), response.Header
	}
	// cached: la seconda richiesta uguale riceve la stessa copia
	cached := func(want bool, method, path string, headers ...string) {
		t.Helper()
		ask(method, path, headers...)
		before := served.Load()
		status, _, header := ask(method, path, headers...)
		if got := served.Load() == before; got != want {
			t.Errorf("%s %s %v: cached %v, want %v (%q)", method, path, headers, got, want, header.Get("X-Nyra-Cache"))
		}
		if status == 200 && header.Get("X-Custom") != "kept" {
			t.Errorf("%s: a header written by hand was lost", path)
		}
	}
	cached(true, "GET", "/")
	cached(true, "GET", "/blog/a")
	cached(true, "GET", "/blog/a?x=1")
	cached(true, "GET", "/blog/a", "Cookie", "_ga=1; tema=scuro")
	cached(true, "GET", "/blog/caff%C3%A8")
	cached(false, "GET", "/?x=1")
	cached(false, "GET", "/noquery/a?x=1")
	cached(false, "GET", "/altro")
	// chi potrebbe essere riconosciuto non riceve la copia degli altri, e non ne lascia
	for _, headers := range [][]string{{"Cookie", "PHPSESSID=1"}, {"Cookie", "_ga=1; utente=2"}, {"Authorization", "Basic YTpi"},
		{"X-Requested-With", "XMLHttpRequest"}, {"X-Forwarded-Host", "evil.test"}, {"Range", "bytes=0-1"}} {
		cached(false, "GET", "/blog/a", headers...)
	}
	cached(false, "POST", "/blog/a")
	cached(false, "HEAD", "/blog/a")
	for _, path := range []string{"/blog/admin", "/blog/ADMIN/x", "/blog/%61dmin", "/blog/x/../admin", "/blog//admin", "/blog/%C3%A8", "/blog/%c3%a8x", "/blog/\xc3\xa8",
		"/blog/cookie", "/blog/private", "/blog/no-store", "/blog/missing", "/blog/video.mp4"} {
		cached(false, "GET", path)
	}
	// ogni esito finisce nel gruppo giusto delle statistiche
	counted := func(want cacheCounts, method, path string, headers ...string) {
		t.Helper()
		access := filepath.Join(dir, "access.log")
		before, _ := os.Stat(access)
		ask(method, path, headers...)
		time.Sleep(20 * time.Millisecond)
		content, _ := os.ReadFile(access)
		var l statsLine
		readHits(strings.NewReader(string(content)), before.Size(), int64(len(content)), func(h hit) { l.add(h) })
		l.Cache.HitMillis, l.Cache.SiteMillis = 0, 0
		if l.Cache != want {
			t.Errorf("%s %s %v: counted as %+v, want %+v\n%s", method, path, headers, l.Cache, want, content[before.Size():])
		}
	}
	counted(cacheCounts{Miss: 1}, "GET", "/blog/counted")
	counted(cacheCounts{Hit: 1}, "GET", "/blog/counted")
	counted(cacheCounts{Visitor: 1}, "GET", "/blog/counted", "Cookie", "PHPSESSID=1")
	counted(cacheCounts{Other: 1}, "POST", "/blog/counted")
	counted(cacheCounts{Uncovered: 1}, "GET", "/altro")
	counted(cacheCounts{Uncovered: 1}, "GET", "/blog/admin")
	for _, path := range []string{"/blog/cookie", "/blog/private", "/blog/no-store", "/blog/missing"} {
		counted(cacheCounts{Refused: 1}, "GET", path)
	}
	counted(cacheCounts{}, "GET", "/blog/video.mp4")

	// indirizzi e lingue diversi, copie diverse
	_, first, _ := ask("GET", "/blog/vary", "Accept-Language", "it")
	_, second, _ := ask("GET", "/blog/vary", "Accept-Language", "en")
	_, third, _ := ask("GET", "/blog/vary", "Accept-Language", "it")
	if !strings.HasSuffix(first, "it") || !strings.HasSuffix(second, "en") || !strings.HasSuffix(third, "it") {
		t.Errorf("Vary is ignored: %q %q %q", first, second, third)
	}
	_, a, _ := ask("GET", "/blog/proto")
	if _, b, _ := ask("GET", "/blog/proto", "X-Forwarded-Proto", "https"); a == b {
		t.Error("X-Forwarded-Proto shares the page")
	}

	if _, uri, header := ask("GET", "/blog/uri?a=%20b&c"); uri != "/blog/uri?a=%20b&c" || header.Get("X-Nyra-Cache") != "MISS" {
		t.Errorf("the site receives %q", uri)
	}

	// tante insieme: una sola arriva al sito
	slow.Store(true)
	before := served.Load()
	var group sync.WaitGroup
	for range 30 {
		group.Add(1)
		go func() {
			defer group.Done()
			if status, _, _ := ask("GET", "/blog/crowd"); status != 200 {
				t.Errorf("status %d", status)
			}
		}()
	}
	group.Wait()
	slow.Store(false)
	if got := served.Load() - before; got != 1 {
		t.Errorf("%d requests reached the site, want 1", got)
	}

	// scaduta e con il sito rotto: resta l'ultima buona
	_, good, _ := ask("GET", "/veloce")
	time.Sleep(2100 * time.Millisecond)
	broken.Store(true)
	for range 3 {
		if status, body, _ := ask("GET", "/veloce"); status != 200 || body != good {
			t.Errorf("broken site: %d %q, want %q", status, body, good)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if status, _, _ := ask("GET", "/blog/new"); status != 500 {
		t.Errorf("status %d for a page never cached", status)
	}
	broken.Store(false)

	// svuotata: si tolgono solo i file
	_, old, _ := ask("GET", "/blog/a")
	entries, _ := os.ReadDir(folder)
	if len(entries) == 0 {
		t.Error("nothing was written")
	}
	for _, entry := range entries {
		os.RemoveAll(filepath.Join(folder, entry.Name()))
	}
	if _, body, _ := ask("GET", "/blog/a"); body == old {
		t.Error("the page survives an empty cache")
	}
	cached(true, "GET", "/blog/a")

	if static == "" {
		return
	}
	for path, want := range map[string]string{"/a.css": "max-age=3600", "/a.png": "max-age=86400", "/a.css?ver=6.4": "max-age=31536000", "/a.css?x=1&v=2": "max-age=31536000",
		"/app.3f2a9c1b.js": "max-age=31536000", "/index-DiwrgT4a.js": "max-age=31536000", "/my-carousel.js": "max-age=3600",
		"/foto-20261231.jpg": "max-age=86400", "/listino.pdf": "", "/manca.css": "", "/altro": "", "/blog/a": ""} {
		if _, _, header := ask("GET", path); header.Get("Cache-Control") != want {
			t.Errorf("%s: Cache-Control %q, want %q", path, header.Get("Cache-Control"), want)
		}
	}
}

func TestNginxCacheProblems(t *testing.T) {
	rules := &cacheRules{Enabled: true, Paths: []cachePath{{"/", 60, false}}}
	for name, item := range map[string]struct {
		site *record
		want bool
	}{
		"php":        {&record{Kind: "php", Engine: "nginx", User: "u", Cache: true, CacheRules: rules}, true},
		"off":        {&record{Kind: "php", Engine: "nginx", User: "u", CacheRules: rules}, false},
		"no rules":   {&record{Kind: "php", Engine: "nginx", User: "u", Cache: true}, false},
		"static":     {&record{Kind: "static", Engine: "nginx", User: "u", Cache: true, CacheRules: rules}, false},
		"system":     {&record{Kind: "php", Engine: "nginx", Cache: true, CacheRules: rules}, false},
		"prestashop": {&record{Kind: "php", Engine: "nginx", User: "u", Rewrite: "prestashop", Cache: true, CacheRules: rules}, false},
	} {
		if got := item.site.usesNginxCache(); got != item.want {
			t.Errorf("%s: %v, want %v", name, got, item.want)
		}
	}
}
