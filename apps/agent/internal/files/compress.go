package files

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/klauspost/compress/flate"
	"github.com/klauspost/compress/gzip"

	"nyra/agent/internal/jobs"
	"nyra/agent/internal/protocol"
	"nyra/agent/internal/system"
)

const (
	compressPrefix = ".nyra-archive-"
	// minFreeBytes: con il disco pieno si fermerebbero anche siti e database
	minFreeBytes = 200 << 20
)

var errVolumeArchive = errors.New("nei volumi Docker gli archivi non sono supportati")

// archiveWriter aggiunge una voce; link vale per i symlink, content per i file.
type archiveWriter interface {
	add(name string, info fs.FileInfo, link string, content io.Reader) error
	Close() error
}

type compression struct {
	*access
	root    *os.Root // la cartella che contiene le voci e l'archivio
	real    string
	names   []string
	target  string // relativo ad access
	name    string // dell'archivio
	format  string
	out     archiveWriter
	files   int
	bytes   int64
	skipped int
	last    time.Time
	logLine func(string)
}

// Compress crea un archivio con alcune voci di una cartella, nella stessa cartella.
func Compress(request *protocol.Request) (any, error) {
	payload := request.Operation.Payload
	directory := payload.String("path")
	if _, ok := parseVolumePath(directory); ok {
		return nil, errVolumeArchive
	}
	a, err := open(request)
	if err != nil {
		return nil, describe(err)
	}
	c := &compression{access: a, names: payload.Strings("names"), name: payload.String("name"), format: payload.String("format")}
	started, err := c.start(directory)
	if err != nil {
		c.close()
		return nil, describe(err)
	}
	return started, nil
}

func (c *compression) close() {
	if c.root != nil {
		c.root.Close()
	}
	c.access.Close()
}

func (c *compression) start(virtual string) (any, error) {
	directory, err := c.resolve(virtual)
	if err != nil {
		return nil, err
	}
	if c.target, err = c.resolveChild(virtual, c.name); err != nil {
		return nil, err
	}
	if err := c.ensureFree(c.target); err != nil {
		return nil, err
	}
	c.real = filepath.Join(c.access.real, directory)
	if c.root, err = c.openRoot(directory); err != nil {
		return nil, err
	}
	for _, name := range c.names {
		if _, err := c.root.Lstat(name); err != nil {
			return nil, err
		}
	}
	return archives.Start(&fileJob{}, []jobs.Step{{Label: "Creo " + c.name, Run: c.run}}, func(error) { c.close() })
}

func (c *compression) run(logLine func(string)) error {
	c.logLine, c.last = logLine, time.Now()
	partial := compressPrefix + rand.Text()
	file, err := c.root.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return describe(err)
	}
	err = c.write(file)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = c.ensureFree(c.target) // può essere comparso nel frattempo
	}
	if err == nil {
		err = c.root.Rename(partial, c.name)
	}
	if err != nil {
		c.root.Remove(partial)
		return describe(err)
	}
	if err := c.adopt(c.target); err != nil {
		return describe(err)
	}
	if c.skipped > 0 {
		logLine(fmt.Sprintf("File speciali saltati: %d", c.skipped))
	}
	logLine(fmt.Sprintf("File aggiunti: %d", c.files))
	return nil
}

func (c *compression) write(file *os.File) error {
	buffered := bufio.NewWriterSize(file, 256<<10)
	if c.format == "tar.gz" {
		compressor := gzip.NewWriter(buffered)
		c.out = &tarWriter{tar.NewWriter(compressor), compressor}
	} else {
		c.out = newZipWriter(buffered)
	}
	for _, name := range c.names {
		if err := c.add(name); err != nil {
			return err
		}
	}
	if err := c.out.Close(); err != nil {
		return err
	}
	return buffered.Flush()
}

func (c *compression) add(name string) error {
	info, err := c.root.Lstat(name)
	if err != nil {
		return named(name, err)
	}
	inside := filepath.ToSlash(name)
	switch mode := info.Mode(); {
	case mode.IsDir():
		if err := c.out.add(inside+"/", info, "", nil); err != nil {
			return err
		}
		children, err := readNames(c.root, name)
		if err != nil {
			return named(name, err)
		}
		for _, child := range children {
			if err := c.add(filepath.Join(name, child)); err != nil {
				return err
			}
		}
		return nil
	case mode&fs.ModeSymlink != 0:
		link, err := c.root.Readlink(name)
		if err != nil {
			return named(name, err)
		}
		return c.out.add(inside, info, link, nil)
	case !mode.IsRegular():
		c.skipped++
		return nil
	}

	file, info, err := openRegular(c.root, name)
	if err != nil {
		return named(name, err)
	}
	defer file.Close()
	// un log può crescere mentre viene letto: vale la dimensione iniziale
	content := &io.LimitedReader{R: file, N: info.Size()}
	if err := c.out.add(inside, info, "", content); err != nil {
		return named(name, err)
	}
	if content.N > 0 {
		return named(name, errors.New("il file è cambiato durante la compressione"))
	}
	c.files++
	c.bytes += info.Size()
	return c.progress()
}

func (c *compression) progress() error {
	if time.Since(c.last) < progressEvery {
		return nil
	}
	c.last = time.Now()
	c.logLine(fmt.Sprintf("%d file, %d MB", c.files, c.bytes>>20))
	if free, err := system.FreeBytes(c.real); err == nil && free < minFreeBytes {
		return errors.New("spazio insufficiente: il disco è quasi pieno")
	}
	return nil
}

func named(name string, err error) error { return fmt.Errorf("%s: %w", name, describe(err)) }

type zipWriter struct{ *zip.Writer }

func newZipWriter(out io.Writer) zipWriter {
	archive := zip.NewWriter(out)
	// i file si scrivono uno alla volta: basta un compressore, riusato
	var compressor *flate.Writer
	archive.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		if compressor != nil {
			compressor.Reset(out)
			return compressor, nil
		}
		var err error
		compressor, err = flate.NewWriter(out, flate.DefaultCompression)
		return compressor, err
	})
	return zipWriter{archive}
}

func (z zipWriter) add(name string, info fs.FileInfo, link string, content io.Reader) error {
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = name
	if content != nil {
		header.Method = zip.Deflate
	}
	entry, err := z.CreateHeader(header)
	if err != nil {
		return err
	}
	if content != nil {
		_, err = io.Copy(entry, content)
	} else if link != "" {
		_, err = io.WriteString(entry, link)
	}
	return err
}

type tarWriter struct {
	*tar.Writer
	compressor io.Closer
}

func (t *tarWriter) add(name string, info fs.FileInfo, link string, content io.Reader) error {
	header, err := tar.FileInfoHeader(info, link)
	if err != nil {
		return err
	}
	header.Name = name
	if err := t.WriteHeader(header); err != nil || content == nil {
		return err
	}
	_, err = io.Copy(t.Writer, content)
	return err
}

func (t *tarWriter) Close() error { return errors.Join(t.Writer.Close(), t.compressor.Close()) }
