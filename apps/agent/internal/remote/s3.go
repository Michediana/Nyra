package remote

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Un file più grande di partBytes si carica a pezzi: in una volta sola S3
// accetta 5 GB, e un errore costringerebbe a ricominciare.
const (
	partBytes = 64 << 20
	maxParts  = 10_000
	attempts  = 3
)

type s3 struct {
	ctx       context.Context
	target    Target
	base      *url.URL
	prefix    string
	client    *http.Client
	partBytes int64
	pause     time.Duration
}

func openS3(ctx context.Context, target Target) *s3 {
	base, _ := url.Parse(strings.TrimSuffix(target.Endpoint, "/")) // già validato
	return &s3{
		ctx: ctx, target: target, base: base, prefix: strings.Trim(target.Folder, "/") + "/",
		partBytes: partBytes, pause: time.Second,
		client: &http.Client{
			Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: dial, TLSHandshakeTimeout: 15 * time.Second},
			// la firma vale per un indirizzo solo
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (s *s3) Close() { s.client.CloseIdleConnections() }

// s3Error è la risposta di errore del servizio.
type s3Error struct {
	Status  int    `xml:"-"`
	Code    string `xml:"Code"`
	Message string `xml:"Message"`
}

func (e *s3Error) Error() string {
	switch e.Code {
	case "SignatureDoesNotMatch":
		return "S3 ha rifiutato la chiave segreta"
	case "InvalidAccessKeyId":
		return "S3 non conosce questa chiave di accesso"
	case "NoSuchBucket":
		return "il bucket non esiste"
	case "RequestTimeTooSkewed":
		return "l'orologio del server è sbagliato: S3 rifiuta le richieste"
	case "PermanentRedirect", "AuthorizationHeaderMalformed":
		return "la regione o l'indirizzo non sono quelli del bucket: " + e.Message
	}
	return "S3: " + cmp.Or(strings.Trim(e.Code+": "+e.Message, ": "), fmt.Sprintf("risposta HTTP %d", e.Status))
}

func responseError(response *http.Response) error {
	out := &s3Error{}
	body, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	xml.Unmarshal(body, out)
	out.Status = response.StatusCode
	return out
}

func temporary(err error) bool {
	var refused *s3Error
	if errors.As(err, &refused) {
		return refused.Status >= 500 || refused.Status == http.StatusTooManyRequests || refused.Status == http.StatusRequestTimeout
	}
	return true // rete
}

// send ripete la richiesta se l'errore è passeggero. key è il nome completo, vuoto
// per il bucket. Chi chiama chiude la risposta.
func (s *s3) send(method, key string, query url.Values, body io.ReaderAt, size int64) (*http.Response, error) {
	hash := sha256.New()
	if size > 0 {
		if _, err := io.Copy(hash, io.NewSectionReader(body, 0, size)); err != nil {
			return nil, err
		}
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	for attempt := 1; ; attempt++ {
		response, err := s.once(method, key, query, body, size, digest)
		if err == nil || attempt == attempts || !temporary(err) {
			return response, err
		}
		select {
		case <-s.ctx.Done():
			return nil, err
		case <-time.After(s.pause * time.Duration(attempt*attempt)):
		}
	}
}

func (s *s3) once(method, key string, query url.Values, body io.ReaderAt, size int64, digest string) (*http.Response, error) {
	address := *s.base
	address.Path = "/" + s.target.Bucket
	if key != "" {
		address.Path += "/" + key
	}
	address.RawPath = escape(address.Path, true)
	address.RawQuery = canonicalQuery(query)
	request, err := http.NewRequestWithContext(s.ctx, method, address.String(), nil)
	if err != nil {
		return nil, err
	}
	if size > 0 {
		request.Body, request.ContentLength = io.NopCloser(io.NewSectionReader(body, 0, size)), size
	}
	sign(request, s.target, digest, time.Now().UTC())
	response, err := s.client.Do(request)
	if err != nil {
		var wrapped *url.Error
		if errors.As(err, &wrapped) { // l'indirizzo completo è solo rumore
			err = wrapped.Err
		}
		return nil, err
	}
	if response.StatusCode/100 != 2 {
		defer response.Body.Close()
		return nil, responseError(response)
	}
	return response, nil
}

// call è send per le risposte brevi, in XML.
func (s *s3) call(method, key string, query url.Values, body []byte, out any) (http.Header, error) {
	response, err := s.send(method, key, query, bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	content, err := io.ReadAll(io.LimitReader(response.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if out != nil {
		if err := xml.Unmarshal(content, out); err != nil {
			return nil, fmt.Errorf("risposta inattesa: l'indirizzo è davvero quello di un servizio S3? (%w)", err)
		}
	}
	return response.Header, nil
}

func (s *s3) List() (map[string]int64, error) {
	out := map[string]int64{}
	query := url.Values{"list-type": {"2"}, "prefix": {s.prefix}}
	for {
		var page struct {
			XMLName  xml.Name `xml:"ListBucketResult"`
			Contents []struct {
				Key  string
				Size int64
			}
			IsTruncated           bool
			NextContinuationToken string
		}
		if _, err := s.call("GET", "", query, nil, &page); err != nil {
			return nil, err
		}
		for _, item := range page.Contents {
			out[strings.TrimPrefix(item.Key, s.prefix)] = item.Size
		}
		if !page.IsTruncated {
			return out, nil
		}
		if page.NextContinuationToken == "" {
			return nil, errors.New("S3 ha restituito un elenco incompleto")
		}
		query.Set("continuation-token", page.NextContinuationToken)
	}
}

func (s *s3) Put(name string, content io.ReaderAt, size int64) (err error) {
	key := s.prefix + name
	if size <= s.partBytes {
		response, err := s.send("PUT", key, nil, content, size)
		if err != nil {
			return err
		}
		return response.Body.Close()
	}

	var started struct {
		UploadID string `xml:"UploadId"`
	}
	if _, err := s.call("POST", key, url.Values{"uploads": {""}}, nil, &started); err != nil {
		return err
	}
	if started.UploadID == "" {
		return errors.New("S3 non ha iniziato il caricamento a pezzi")
	}
	upload := url.Values{"uploadId": {started.UploadID}}
	defer func() {
		if err != nil { // i pezzi già caricati si pagherebbero
			s.call("DELETE", key, upload, nil, nil)
		}
	}()
	type part struct {
		PartNumber int
		ETag       string
	}
	complete := struct {
		XMLName xml.Name `xml:"CompleteMultipartUpload"`
		Part    []part
	}{}
	length := max(s.partBytes, size/maxParts+1)
	for offset := int64(0); offset < size; offset += length {
		number := len(complete.Part) + 1
		chunk := min(length, size-offset)
		response, err := s.send("PUT", key, url.Values{"uploadId": {started.UploadID}, "partNumber": {strconv.Itoa(number)}},
			io.NewSectionReader(content, offset, chunk), chunk)
		if err != nil {
			return err
		}
		response.Body.Close()
		complete.Part = append(complete.Part, part{number, response.Header.Get("ETag")})
	}
	body, err := xml.Marshal(complete)
	if err != nil {
		return err
	}
	// qui un errore può arrivare anche con lo stato 200
	var result struct {
		XMLName xml.Name
		s3Error
	}
	if _, err := s.call("POST", key, upload, body, &result); err != nil {
		return err
	}
	if result.XMLName.Local == "Error" {
		return &result.s3Error
	}
	return nil
}

func (s *s3) Get(name string, out io.Writer) error {
	response, err := s.send("GET", s.prefix+name, nil, nil, 0)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}

func (s *s3) Remove(name string) error {
	_, err := s.call("DELETE", s.prefix+name, nil, nil, nil)
	var refused *s3Error
	if errors.As(err, &refused) && refused.Code == "NoSuchKey" {
		return nil
	}
	return err
}

// Clean: i pezzi di un caricamento interrotto non si vedono, ma si pagano.
func (s *s3) Clean() error {
	var page struct {
		XMLName xml.Name `xml:"ListMultipartUploadsResult"`
		Upload  []struct {
			Key      string
			UploadID string `xml:"UploadId"`
		}
	}
	if _, err := s.call("GET", "", url.Values{"uploads": {""}, "prefix": {s.prefix}}, nil, &page); err != nil {
		return err
	}
	var failed error
	for _, item := range page.Upload {
		if strings.HasPrefix(item.Key, s.prefix) {
			_, err := s.call("DELETE", item.Key, url.Values{"uploadId": {item.UploadID}}, nil, nil)
			failed = errors.Join(failed, err)
		}
	}
	return failed
}

// ------------------------------------------------------------------ firma
// https://docs.aws.amazon.com/AmazonS3/latest/API/sig-v4-header-based-auth.html

func escape(text string, keepSlash bool) string {
	var out strings.Builder
	for _, c := range []byte(text) {
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9',
			strings.IndexByte("-._~", c) >= 0, c == '/' && keepSlash:
			out.WriteByte(c)
		default:
			fmt.Fprintf(&out, "%%%02X", c)
		}
	}
	return out.String()
}

func canonicalQuery(query url.Values) string {
	pairs := []string{}
	for name, values := range query {
		for _, value := range values {
			pairs = append(pairs, escape(name, false)+"="+escape(value, false))
		}
	}
	slices.Sort(pairs)
	return strings.Join(pairs, "&")
}

func mac(key []byte, text string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(text))
	return h.Sum(nil)
}

// sign firma tutte le intestazioni già presenti in request, oltre alle sue.
func sign(request *http.Request, target Target, digest string, now time.Time) {
	stamp, day := now.Format("20060102T150405Z"), now.Format("20060102")
	request.Header.Set("X-Amz-Date", stamp)
	request.Header.Set("X-Amz-Content-Sha256", digest)
	headers := map[string]string{"host": request.URL.Host}
	names := []string{"host"}
	for name, values := range request.Header {
		name = strings.ToLower(name)
		headers[name] = strings.TrimSpace(strings.Join(values, ","))
		names = append(names, name)
	}
	slices.Sort(names)
	var lines strings.Builder
	for _, name := range names {
		lines.WriteString(name + ":" + headers[name] + "\n")
	}
	signed := strings.Join(names, ";")
	canonical := strings.Join([]string{request.Method, request.URL.EscapedPath(), request.URL.RawQuery, lines.String(), signed, digest}, "\n")
	sum := sha256.Sum256([]byte(canonical))
	scope := day + "/" + target.Region + "/s3/aws4_request"
	key := mac(mac(mac(mac([]byte("AWS4"+target.SecretKey), day), target.Region), "s3"), "aws4_request")
	signature := hex.EncodeToString(mac(key, "AWS4-HMAC-SHA256\n"+stamp+"\n"+scope+"\n"+hex.EncodeToString(sum[:])))
	request.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+target.AccessKey+"/"+scope+
		",SignedHeaders="+signed+",Signature="+signature)
}
