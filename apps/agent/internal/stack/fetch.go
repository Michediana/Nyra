package stack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

const (
	maxIndexBytes   = 16 << 20
	maxPackageBytes = 1 << 30
)

var (
	client = &http.Client{Timeout: 30 * time.Second}
	// non sommergere di richieste i server dei produttori
	slots = make(chan struct{}, 16)
)

// download salva un file in path. Non passa da client: il suo limite di tempo
// vale per l'intera risposta e un pacchetto può richiedere molto di più.
func download(url, path string, limit int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", url, response.StatusCode)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	written, err := io.Copy(file, io.LimitReader(response.Body, limit+1))
	if err == nil && written > limit {
		err = fmt.Errorf("%s: file troppo grande", url)
	}
	return errors.Join(err, file.Close())
}

var errNotFound = errors.New("not found")

// request riprova una volta: su molte richieste un errore passeggero è normale.
func request(method, url string) (body []byte, err error) {
	slots <- struct{}{}
	defer func() { <-slots }()
	for range 2 {
		if body, err = requestOnce(method, url); err == nil || errors.Is(err, errNotFound) {
			break
		}
	}
	return body, err
}

func requestOnce(method, url string) ([]byte, error) {
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
		return io.ReadAll(io.LimitReader(response.Body, maxIndexBytes))
	case http.StatusNotFound, http.StatusGone:
		return nil, errNotFound
	}
	return nil, fmt.Errorf("%s: HTTP %d", url, response.StatusCode)
}

func fetch(url string) ([]byte, error) { return request(http.MethodGet, url) }

func fetchJSON(url string, target any) error {
	body, err := fetch(url)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, target)
}

func exists(url string) (bool, error) {
	_, err := request(http.MethodHead, url)
	if errors.Is(err, errNotFound) {
		return false, nil
	}
	return err == nil, err
}
