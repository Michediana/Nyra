// Package system è l'unico punto dell'agent che lancia programmi: i file
// _unix e _windows contengono le differenze tra piattaforme.
package system

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
)

type CommandResult struct {
	Stdout string `json:"stdout"`
}

// Exec lancia un binario con argomenti separati, senza mai passare da una
// shell. input nil significa nessuno stdin. I messaggi sono sempre in inglese,
// perché di alcuni comandi si interpreta il testo.
func Exec(input []byte, binary string, args ...string) (stdout, stderr string, err error) {
	var out, errOut bytes.Buffer
	cmd := exec.Command(binary, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err = cmd.Run()
	return out.String(), errOut.String(), err
}

// run restituisce l'output come risultato dell'operazione, e stderr come errore.
func run(binary string, args ...string) (any, error) {
	stdout, stderr, err := Exec(nil, binary, args...)
	if err != nil {
		if detail := strings.TrimSpace(stderr); detail != "" {
			return nil, errors.New(detail)
		}
		return nil, err
	}
	return CommandResult{Stdout: strings.TrimSpace(stdout)}, nil
}

// ExecTail esegue un comando e restituisce insieme stdout e stderr, tenendo
// solo gli ultimi limit byte.
func ExecTail(limit int, binary string, args ...string) (string, error) {
	output := &tail{limit: limit}
	cmd := exec.Command(binary, args...)
	cmd.Stdout = output // lo stesso writer: os/exec non lo usa mai in parallelo
	cmd.Stderr = output
	err := cmd.Run()
	return string(output.last()), err
}

type tail struct {
	limit int
	data  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.data = append(t.data, p...)
	if len(t.data) > 2*t.limit {
		t.data = append([]byte(nil), t.last()...)
	}
	return len(p), nil
}

func (t *tail) last() []byte { return t.data[max(0, len(t.data)-t.limit):] }
