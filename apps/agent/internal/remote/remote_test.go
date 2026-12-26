package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Gli esempi della documentazione di Amazon.
func TestSignature(t *testing.T) {
	target := Target{AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", Region: "us-east-1"}
	const empty = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	for query, want := range map[string]string{
		"/test.txt":             "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41",
		"/?max-keys=2&prefix=J": "34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7",
	} {
		request, _ := http.NewRequest("GET", "https://examplebucket.s3.amazonaws.com"+query, nil)
		if query == "/test.txt" {
			request.Header.Set("Range", "bytes=0-9")
		}
		sign(request, target, empty, time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
		if got := request.Header.Get("Authorization"); !strings.HasSuffix(got, "Signature="+want) {
			t.Errorf("%s: %s", query, got)
		}
	}
}

// exercise prova una destinazione vuota. big supera la dimensione di un pezzo.
func exercise(t *testing.T, store Store, big int) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if files, err := store.List(); err != nil || len(files) != 0 {
		t.Fatalf("la destinazione non è vuota: %v %v", files, err)
	}
	random := make([]byte, big)
	rand.Read(random)
	contents := map[string][]byte{
		"mariadb/11.4/a_perché no+1%2F&=~'(x)*!;,@$#.sql.gz": []byte("piccolo"),
		"mysql/8.4/grande.sql.gz":                            random,
	}
	want := map[string]int64{}
	for name, content := range contents {
		check(store.Put(name, bytes.NewReader([]byte("prima")), 5))
		check(store.Put(name, bytes.NewReader(content), int64(len(content)))) // sostituisce
		want[name] = int64(len(content))
	}
	check(store.Clean())
	files, err := store.List()
	if err != nil || !maps.Equal(files, want) {
		t.Fatalf("elenco inatteso: %v %v", files, err)
	}
	for name, content := range contents {
		var out bytes.Buffer
		if err := store.Get(name, &out); err != nil || !bytes.Equal(out.Bytes(), content) {
			t.Errorf("%s: contenuto diverso (%d byte) %v", name, out.Len(), err)
		}
		check(store.Remove(name))
		check(store.Remove(name)) // non c'è più: va bene lo stesso
	}
	if err := store.Get("mysql/8.4/grande.sql.gz", io.Discard); err == nil {
		t.Error("un file eliminato non si dovrebbe leggere")
	}
	if files, err := store.List(); err != nil || len(files) != 0 {
		t.Errorf("è rimasto qualcosa: %v %v", files, err)
	}
}

// TestS3Real usa un servizio vero: NYRA_TEST_S3=indirizzo,bucket,chiave,segreto.
// Scrive e cancella solo nella cartella nyra-test.
func TestS3Real(t *testing.T) {
	settings := strings.Split(os.Getenv("NYRA_TEST_S3"), ",")
	if len(settings) != 4 {
		t.Skip("set NYRA_TEST_S3")
	}
	target := Target{Kind: "s3", Folder: "nyra-test", Region: "us-east-1", Endpoint: settings[0], Bucket: settings[1], AccessKey: settings[2], SecretKey: settings[3]}
	store := openS3(t.Context(), target)
	defer store.Close()
	store.partBytes = 5 << 20 // il minimo di S3
	exercise(t, store, 12<<20+7)

	// più file di quanti ne stanno in una pagina dell'elenco
	many := make(chan int)
	failed := make(chan error, 8)
	for range 8 {
		go func() {
			var err error
			for i := range many {
				err = errors.Join(err, store.Put(fmt.Sprintf("redis/8/%d.rdb.gz", i), strings.NewReader("x"), 1))
			}
			failed <- err
		}()
	}
	for i := range 1005 {
		many <- i
	}
	close(many)
	for range 8 {
		if err := <-failed; err != nil {
			t.Fatal(err)
		}
	}
	files, err := store.List()
	if err != nil || len(files) != 1005 {
		t.Errorf("elenco incompleto: %d %v", len(files), err)
	}
	for name := range files {
		store.Remove(name)
	}

	target.SecretKey = "sbagliata"
	if _, err := openS3(t.Context(), target).List(); err == nil || strings.Contains(err.Error(), "sbagliata") {
		t.Errorf("errore inatteso: %v", err)
	}
}

func TestS3Errors(t *testing.T) {
	var requests []string
	answer := func(int) (int, string) { return 200, "" }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		requests = append(requests, r.Method+" "+r.URL.RawQuery)
		status, body := answer(len(requests))
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	defer server.Close()
	reset := func(next func(int) (int, string)) *s3 {
		requests, answer = nil, next
		store := openS3(t.Context(), Target{Folder: "f", Endpoint: server.URL, Bucket: "bucket", Region: "r"})
		store.partBytes, store.pause = 4, time.Millisecond
		return store
	}
	fails := func(err error, want string, count int) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) || len(requests) != count {
			t.Errorf("%v dopo %q, atteso %q dopo %d richieste", err, requests, want, count)
		}
	}
	// gli errori passeggeri si riprovano, gli altri no
	store := reset(func(n int) (int, string) {
		if n < 3 {
			return 503, "<Error><Code>SlowDown</Code></Error>"
		}
		return 200, ""
	})
	if err := store.Put("a", strings.NewReader("abc"), 3); err != nil || len(requests) != 3 {
		t.Errorf("%v %q", err, requests)
	}
	store = reset(func(int) (int, string) {
		return 403, "<Error><Code>SignatureDoesNotMatch</Code><Message>x</Message></Error>"
	})
	fails(store.Put("a", strings.NewReader("abc"), 3), "chiave segreta", 1)
	store = reset(func(int) (int, string) { return 301, "" })
	fails(store.Remove("a"), "HTTP 301", 1)
	store = reset(func(int) (int, string) { return 200, "<html><body>ciao</body></html>" })
	_, err := store.List()
	fails(err, "risposta inattesa", 1)

	// un errore a metà annulla il caricamento, anche se arriva con lo stato 200
	for name, c := range map[string]struct {
		failing int
		status  int
		count   int
	}{"pezzo": {3, 403, 4}, "conclusione": {4, 200, 5}} {
		store = reset(func(n int) (int, string) {
			switch n {
			case 1:
				return 200, "<InitiateMultipartUploadResult><UploadId>u1</UploadId></InitiateMultipartUploadResult>"
			case c.failing:
				return c.status, "<Error><Code>InternalError</Code><Message>guasto</Message></Error>"
			}
			return 200, ""
		})
		fails(store.Put("a", strings.NewReader("abcdefg"), 7), "guasto", c.count)
		if last := requests[len(requests)-1]; last != "DELETE uploadId=u1" {
			t.Errorf("%s: il caricamento non è stato annullato: %q", name, requests)
		}
	}
}

// startSFTP avvia un server in memoria e restituisce l'indirizzo.
func startSFTP(t *testing.T, password string, authorized ssh.PublicKey) Target {
	t.Helper()
	private, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := ssh.ParsePrivateKey(private)
	config := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, got []byte) (*ssh.Permissions, error) {
			if string(got) != password {
				return nil, errors.New("no")
			}
			return nil, nil
		},
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if authorized == nil || !bytes.Equal(key.Marshal(), authorized.Marshal()) {
				return nil, errors.New("no")
			}
			return nil, nil
		},
	}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	files := sftp.InMemHandler()
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				_, channels, requests, err := ssh.NewServerConn(raw, config)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(requests)
				for incoming := range channels {
					channel, requests, _ := incoming.Accept()
					go func() {
						for request := range requests {
							request.Reply(request.Type == "subsystem", nil)
						}
					}()
					go sftp.NewRequestServer(channel, files).Serve()
				}
			}()
		}
	}()
	return Target{Kind: "sftp", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Username: "u", Folder: "/copie/server1"}
}

func TestSFTP(t *testing.T) {
	private, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	line, err := PublicKey(private)
	if err != nil {
		t.Fatal(err)
	}
	public, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	target := startSFTP(t, "giusta", public)
	target.Password = "giusta"

	// prima di mandare la password la chiave del server va confermata
	var unknown *HostKeyError
	if _, err := Open(t.Context(), target); !errors.As(err, &unknown) || !strings.HasPrefix(unknown.Received, "ssh-ed25519 SHA256:") {
		t.Fatalf("errore inatteso: %v", err)
	}
	target.HostKey = "ssh-ed25519 SHA256:altra"
	if _, err := Open(t.Context(), target); !errors.As(err, &unknown) || !strings.Contains(err.Error(), "è cambiata") {
		t.Fatalf("errore inatteso: %v", err)
	}
	target.HostKey = unknown.Received
	target.Password = "sbagliata"
	if _, err := Open(t.Context(), target); err == nil || !strings.Contains(err.Error(), "rifiutato") || strings.Contains(err.Error(), "sbagliata") {
		t.Fatalf("errore inatteso: %v", err)
	}
	for _, password := range []string{"giusta", ""} {
		target.Password, target.PrivateKey = password, private
		store, err := Open(t.Context(), target)
		if err != nil {
			t.Fatal(err)
		}
		exercise(t, store, 3<<20+5)

		// una copia interrotta non compare, e si elimina
		client := store.(*sftpStore).client
		if err := client.MkdirAll("/copie/server1/redis/8"); err != nil {
			t.Fatal(err)
		}
		file, err := client.Create(path.Join("/copie/server1/redis/8/a.rdb.gz" + partial))
		if err != nil {
			t.Fatal(err)
		}
		file.Close()
		if files, err := store.List(); err != nil || len(files) != 0 {
			t.Errorf("%v %v", files, err)
		}
		if err := store.Clean(); err != nil {
			t.Error(err)
		}
		if left, _ := client.ReadDir("/copie/server1/redis/8"); len(left) != 0 {
			t.Errorf("è rimasto %v", left)
		}
		store.Close()
	}

	// la fine del contesto chiude un collegamento in corso
	ctx, cancel := context.WithCancel(t.Context())
	store, err := Open(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	time.Sleep(50 * time.Millisecond)
	if _, err := store.List(); err == nil {
		t.Error("il collegamento dovrebbe essere chiuso")
	}
}
