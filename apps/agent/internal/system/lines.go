package system

import (
	"io"
	"os"
	"strings"
)

// MaxLogBytes è quanto si legge al massimo dalla fine di un log.
const MaxLogBytes = 1 << 20

// LastLines legge solo la fine del file: un log può essere enorme.
func LastLines(file *os.File, lines int) (string, error) {
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	start := max(0, info.Size()-MaxLogBytes)
	content, err := io.ReadAll(io.NewSectionReader(file, start, MaxLogBytes))
	if err != nil {
		return "", err
	}
	text := strings.ToValidUTF8(string(content), "�")
	if start > 0 { // la prima riga è a metà
		_, text, _ = strings.Cut(text, "\n")
	}
	all := strings.Split(strings.TrimRight(text, "\n"), "\n")
	return strings.Join(all[max(0, len(all)-lines):], "\n"), nil
}
