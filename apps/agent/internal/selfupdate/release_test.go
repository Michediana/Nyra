package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallerHasTheSameKey(t *testing.T) {
	installer, err := os.ReadFile("../../../../release/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	plain := func(b []byte) string { return strings.TrimSpace(strings.ReplaceAll(string(b), "\r", "")) }
	if !strings.Contains(plain(installer), plain(releasePub)) {
		t.Error("install.sh e release.pub hanno chiavi diverse")
	}
	if _, err := parsePublicKey(releasePub); err != nil {
		t.Error(err)
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.10.0", "0.9.9", true}, {"1.0.0", "0.99.99", true}, {"0.1.0", "0.1.0", false},
		{"0.1.0", "0.1.1", false}, {"0.2.0", "dev", false}, {"", "0.1.0", false}} {
		if newer(c.a, c.b) != c.want {
			t.Errorf("newer(%q, %q)", c.a, c.b)
		}
	}
}

func archiveWith(t *testing.T, headers ...tar.Header) []byte {
	t.Helper()
	var out bytes.Buffer
	zipped := gzip.NewWriter(&out)
	archive := tar.NewWriter(zipped)
	for _, header := range headers {
		if header.Typeflag == tar.TypeReg {
			header.Size = 2
		}
		if err := archive.WriteHeader(&header); err != nil {
			t.Fatal(err)
		}
		if header.Typeflag == tar.TypeReg {
			archive.Write([]byte("ok"))
		}
	}
	archive.Close()
	zipped.Close()
	return out.Bytes()
}

func TestVerifiedAndObtain(t *testing.T) {
	public, private, _ := ed25519.GenerateKey(nil)
	content := archiveWith(t, tar.Header{Name: "./", Typeflag: tar.TypeDir}, tar.Header{Name: "./web/index.html", Typeflag: tar.TypeReg})
	line := func(version, arch string) string {
		return fmt.Sprintf("%x  nyra-%s-linux-%s.tar.gz\n", sha256.Sum256(content), version, arch)
	}
	sums := []byte(line("0.2.0", "amd64") + line("0.2.0", "arm64") + strings.Repeat("0", 64) + "  install.sh\n")
	r, err := verified(public, sums, ed25519.Sign(private, sums), "amd64")
	if err != nil || r.version != "0.2.0" || r.name != "nyra-0.2.0-linux-amd64.tar.gz" {
		t.Fatalf("%+v %v", r, err)
	}
	signature := ed25519.Sign(private, sums)
	if _, err := verified(public, bytes.Replace(sums, []byte("0.2.0"), []byte("0.3.0"), 1), signature, "amd64"); err == nil {
		t.Error("accettato un elenco modificato")
	}
	if _, err := verified(public, sums, signature, "riscv64"); err == nil {
		t.Error("accettata un'architettura che non c'è")
	}
	double := []byte(line("0.2.0", "amd64") + line("0.1.0", "amd64"))
	if _, err := verified(public, double, ed25519.Sign(private, double), "amd64"); err == nil {
		t.Error("accettati due pacchetti")
	}

	served := content
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(served) }))
	defer server.Close()
	dir := filepath.Join(t.TempDir(), "nyra.new")
	if err := obtain(server.URL, r, dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "web", "index.html")); string(got) != "ok" {
		t.Errorf("contenuto %q", got)
	}
	served = append([]byte{}, content...)
	served[len(served)-1] ^= 1
	if err := obtain(server.URL, r, dir); err == nil {
		t.Error("accettato un pacchetto rovinato")
	}
}

func TestUnpackRefusesEscapes(t *testing.T) {
	for _, header := range []tar.Header{
		{Name: "../fuori", Typeflag: tar.TypeReg},
		{Name: "link", Linkname: "/etc", Typeflag: tar.TypeSymlink},
	} {
		if err := unpack(bytes.NewReader(archiveWith(t, header)), t.TempDir()); err == nil {
			t.Errorf("accettato %s", header.Name)
		}
	}
}
