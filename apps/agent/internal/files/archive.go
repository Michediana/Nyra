package files

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/bzip2"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/bodgit/sevenzip"
	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"
	"github.com/nwaples/rardecode/v2"
	"github.com/ulikunitz/xz"
	"golang.org/x/text/encoding/charmap"
)

var (
	errNotArchive     = errors.New("il file non è un archivio riconosciuto, oppure è incompleto")
	errDamagedArchive = errors.New("l'archivio è danneggiato o usa una compressione non supportata")
	errLockedArchive  = errors.New("l'archivio è protetto da password")
	errSplitArchive   = errors.New("l'archivio è diviso in più file: non è supportato")
)

type memberKind int

const (
	memberFile memberKind = iota
	memberDirectory
	memberLink // symlink, hardlink e file speciali: non si estraggono
)

// member è una voce di un archivio. open vale solo durante la visita.
type member struct {
	name       string // separato da "/"
	kind       memberKind
	executable bool
	size       int64 // -1 se l'archivio non lo dice
	open       func() (io.ReadCloser, error)
}

// walkArchive visita le voci di un archivio nell'ordine in cui sono scritte. Il
// formato lo decide il contenuto, non il nome.
func walkArchive(file *os.File, size int64, name string, visit func(member) error) error {
	head := make([]byte, 512)
	n, err := file.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	head = head[:n]
	content := io.NewSectionReader(file, 0, size)
	lower := strings.ToLower(name)
	starts := func(magic string) bool { return bytes.HasPrefix(head, []byte(magic)) }

	var stream io.Reader
	err = nil // un file più corto di 512 byte non è un errore
	switch {
	case starts("PK\x03\x04"), starts("PK\x05\x06"):
		return walkZip(content, size, visit)
	case starts("7z\xbc\xaf\x27\x1c"):
		return walk7z(content, size, visit)
	case starts("Rar!\x1a\x07"):
		return walkRar(content, visit)
	case starts("\x1f\x8b"):
		stream, err = gzip.NewReader(content)
	case starts("BZh"):
		stream = bzip2.NewReader(content)
	case starts("\xfd7zXZ\x00"):
		stream, err = xz.NewReader(bufio.NewReader(content))
	case starts("\x28\xb5\x2f\xfd"):
		var decoder *zstd.Decoder
		// un solo thread e poca memoria: l'agent convive con i siti
		decoder, err = zstd.NewReader(content, zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true))
		if err == nil {
			defer decoder.Close()
			stream = decoder
		}
	case isTar(head) || strings.HasSuffix(lower, ".tar"):
		return walkTar(content, visit)
	default:
		return errNotArchive
	}
	if err != nil {
		return archiveError(err)
	}

	// dentro ci può essere un tar oppure un file solo, come dump.sql.gz
	reader := bufio.NewReaderSize(stream, 64<<10)
	inside, err := reader.Peek(512)
	if err != nil && !errors.Is(err, io.EOF) {
		return archiveError(err)
	}
	extension := path.Ext(lower)
	if isTar(inside) || strings.HasSuffix(strings.TrimSuffix(lower, extension), ".tar") || strings.HasPrefix(extension, ".t") {
		return walkTar(reader, visit)
	}
	single := name[:len(name)-len(extension)]
	if single == "" || extension == "" {
		single = name + ".estratto"
	}
	return visit(member{name: single, size: -1, open: func() (io.ReadCloser, error) { return io.NopCloser(reader), nil }})
}

func isTar(head []byte) bool { return len(head) >= 262 && string(head[257:262]) == "ustar" }

func walkZip(content io.ReaderAt, size int64, visit func(member) error) error {
	archive, err := zip.NewReader(content, size)
	if err != nil {
		return errNotArchive
	}
	for _, f := range archive.File {
		mode := f.Mode()
		m := member{name: slashes(dosName(f.Name)), executable: mode&0o111 != 0, size: int64(f.UncompressedSize64), open: f.Open}
		switch {
		// alcuni programmi per Windows separano le cartelle con "\"
		case mode.IsDir() || strings.HasSuffix(f.Name, `\`):
			m.kind = memberDirectory
		case !mode.IsRegular():
			m.kind = memberLink
		case f.Flags&1 != 0:
			return errLockedArchive
		case f.Method != zip.Store && f.Method != zip.Deflate:
			return errDamagedArchive
		}
		if err := visit(m); err != nil {
			return err
		}
	}
	return nil
}

func walk7z(content io.ReaderAt, size int64, visit func(member) error) error {
	archive, err := sevenzip.NewReader(content, size)
	if err != nil {
		return archiveError(err)
	}
	for _, f := range archive.File {
		mode := f.Mode()
		m := member{name: slashes(f.Name), executable: mode&0o111 != 0, size: int64(f.UncompressedSize)}
		m.open = func() (io.ReadCloser, error) {
			content, err := f.Open()
			if err != nil || f.CRC32 == 0 {
				return content, err
			}
			return &checked{ReadCloser: content, want: f.CRC32}, nil
		}
		switch {
		case mode.IsDir():
			m.kind = memberDirectory
		case !mode.IsRegular():
			m.kind = memberLink
		}
		if err := visit(m); err != nil {
			return err
		}
	}
	return nil
}

// checked verifica il CRC, che la libreria per i 7z lascia a chi legge.
type checked struct {
	io.ReadCloser
	sum, want uint32
}

func (c *checked) Read(p []byte) (int, error) {
	n, err := c.ReadCloser.Read(p)
	c.sum = crc32.Update(c.sum, crc32.IEEETable, p[:n])
	if errors.Is(err, io.EOF) && c.sum != c.want {
		return n, errDamagedArchive
	}
	return n, err
}

func walkRar(content io.Reader, visit func(member) error) error {
	archive, err := rardecode.NewReader(content, rardecode.MaxDictionarySize(1<<30))
	if err != nil {
		return archiveError(err)
	}
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return archiveError(err)
		}
		if header.Encrypted || header.HeaderEncrypted {
			return errLockedArchive
		}
		mode := header.Mode()
		m := member{name: slashes(header.Name), executable: header.HostOS != rardecode.HostOSWindows && mode&0o111 != 0,
			size: header.UnPackedSize, open: func() (io.ReadCloser, error) { return io.NopCloser(archive), nil }}
		if header.UnKnownSize {
			m.size = -1
		}
		switch {
		case header.IsDir:
			m.kind = memberDirectory
		case header.LinkType != 0 || !mode.IsRegular():
			m.kind = memberLink
		}
		if err := visit(m); err != nil {
			return err
		}
	}
}

func walkTar(content io.Reader, visit func(member) error) error {
	archive := tar.NewReader(content)
	for first := true; ; first = false {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			if first {
				return errNotArchive
			}
			return archiveError(err)
		}
		m := member{name: dosName(header.Name), executable: header.Mode&0o111 != 0, size: header.Size,
			open: func() (io.ReadCloser, error) { return io.NopCloser(archive), nil }}
		switch header.Typeflag {
		case tar.TypeXGlobalHeader: // metadati, ad esempio di git archive
			continue
		case tar.TypeReg, tar.TypeGNUSparse:
		case tar.TypeDir:
			m.kind = memberDirectory
		default:
			m.kind = memberLink
		}
		if err := visit(m); err != nil {
			return err
		}
	}
}

func slashes(name string) string { return strings.ReplaceAll(name, `\`, "/") }

// dosName: Esplora file di Windows scrive i nomi con la codifica del DOS.
func dosName(name string) string {
	if !utf8.ValidString(name) {
		if decoded, err := charmap.CodePage850.NewDecoder().String(name); err == nil {
			return decoded
		}
	}
	return name
}

// archiveError traduce gli errori delle librerie che leggono gli archivi.
func archiveError(err error) error {
	var sevenZip *sevenzip.ReadError
	switch {
	case errors.As(err, &sevenZip) && sevenZip.Encrypted,
		errors.Is(err, rardecode.ErrArchiveEncrypted), errors.Is(err, rardecode.ErrArchivedFileEncrypted):
		return errLockedArchive
	case errors.Is(err, rardecode.ErrMultiVolume):
		return errSplitArchive
	}
	return errDamagedArchive
}
