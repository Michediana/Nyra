// Package contract verifica il comportamento dell'agent visto dal socket. Gli
// stessi test girano contro l'agent Go e quello Node:
//
//	NYRA_AGENT_CMD='["./nyra-agent"]' go test ./contract
//	NYRA_AGENT_KIND=node NYRA_AGENT_CMD='["node","../../agent/dist/index.js"]' go test ./contract
//
// I percorsi relativi partono da apps/agent-go/contract. Senza la variabile
// viene compilato e avviato l'agent Go.
package contract

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type object = map[string]any

const missingService = "nyra-contract-missing-service"

type harness struct {
	socket string
	audit  string
}

// agentBinary è l'agent Go, compilato una volta sola per tutti i test.
var agentBinary string

func TestMain(m *testing.M) { os.Exit(runTests(m)) }

func runTests(m *testing.M) int {
	if os.Getenv("NYRA_AGENT_CMD") == "" {
		dir, err := os.MkdirTemp("", "nyra-agent")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(dir)
		agentBinary = filepath.Join(dir, "agent.exe")
		if out, err := exec.Command("go", "build", "-o", agentBinary, "..").CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "build: %v\n%s", err, out)
			return 1
		}
	}
	return m.Run()
}

func start(t *testing.T, extraEnv ...string) harness {
	t.Helper()
	var command []string
	if raw := os.Getenv("NYRA_AGENT_CMD"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &command); err != nil || len(command) == 0 {
			t.Fatalf("NYRA_AGENT_CMD must be a JSON array of strings: %v", err)
		}
	} else {
		command = []string{agentBinary}
	}

	h := harness{socket: socketPath(t), audit: filepath.Join(t.TempDir(), "audit.log")}
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Env = append(os.Environ(), "NYRA_AGENT_SOCKET_PATH="+h.socket, "NYRA_AUDIT_LOG_PATH="+h.audit)
	cmd.Env = append(cmd.Env, extraEnv...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		conn, err := dial(h.socket)
		if err == nil {
			conn.Close()
			return h
		}
		if time.Now().After(deadline) {
			t.Fatalf("agent did not start: %v", err)
		}
	}
}

func (h harness) connect(t *testing.T) net.Conn {
	t.Helper()
	conn, err := dial(h.socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	return conn
}

func frame(payload []byte) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(payload))), payload...)
}

func send(t *testing.T, conn net.Conn, message any) {
	t.Helper()
	payload, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(frame(payload)); err != nil {
		t.Fatal(err)
	}
}

func receive(t *testing.T, conn net.Conn) object {
	t.Helper()
	var header [4]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		t.Fatalf("no response: %v", err)
	}
	payload := make([]byte, binary.BigEndian.Uint32(header[:]))
	if _, err := io.ReadFull(conn, payload); err != nil {
		t.Fatal(err)
	}
	var response object
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func request(id, opType string, payload object) object {
	return object{
		"id":        id,
		"identity":  object{"userId": "u1", "username": "test", "role": "admin"},
		"operation": object{"type": opType, "payload": payload},
	}
}

func TestInvalidRequestsAreRejected(t *testing.T) {
	t.Parallel()
	h := start(t)
	noIdentity := request("x", "service.restart", object{"service": missingService})
	delete(noIdentity, "identity")
	badRole := request("x", "service.restart", object{"service": missingService})
	badRole["identity"].(object)["role"] = "root"

	cases := map[string]any{
		"not an object":     []any{1, 2},
		"missing identity":  noIdentity,
		"unknown role":      badRole,
		"unknown operation": request("x", "shell.exec", object{"command": "id"}),
		"missing payload":   request("x", "service.restart", nil),
		"missing service":   request("x", "service.restart", object{}),
		"service not text":  request("x", "service.restart", object{"service": 1}),
		"service as flag":   request("x", "service.restart", object{"service": "--help"}),
		"shell characters":  request("x", "service.restart", object{"service": "a;id"}),
		"trailing newline":  request("x", "service.restart", object{"service": "nginx\n"}),
		"wrong field case":  request("x", "service.restart", object{"Service": missingService}),
	}
	for name, message := range cases {
		t.Run(name, func(t *testing.T) {
			conn := h.connect(t)
			send(t, conn, message)
			got := receive(t, conn)
			errorText, _ := got["error"].(string)
			if got["ok"] != false || got["id"] != "unknown" || !strings.HasPrefix(errorText, "invalid request: ") {
				t.Fatalf("unexpected response: %v", got)
			}
		})
	}
	if content, _ := os.ReadFile(h.audit); len(content) != 0 {
		t.Fatalf("invalid requests must not reach the audit log: %s", content)
	}
}

func TestBrokenFramesCloseTheConnection(t *testing.T) {
	t.Parallel()
	h := start(t)
	cases := map[string][]byte{
		"invalid json": frame([]byte("{nope")),
		"empty":        frame(nil),
		"oversized":    binary.BigEndian.AppendUint32(nil, 8*1024*1024+1),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			conn := h.connect(t)
			if _, err := conn.Write(raw); err != nil {
				t.Fatal(err)
			}
			n, err := conn.Read(make([]byte, 1))
			if timeout, ok := err.(net.Error); n != 0 || err == nil || ok && timeout.Timeout() {
				t.Fatalf("expected a closed connection, got n=%d err=%v", n, err)
			}
		})
	}
	// l'agent deve restare in piedi
	conn := h.connect(t)
	send(t, conn, request("alive", "user.create", object{"username": "test"}))
	if got := receive(t, conn); got["id"] != "alive" {
		t.Fatalf("unexpected response: %v", got)
	}
}

func TestSplitAndMultiplexedFrames(t *testing.T) {
	t.Parallel()
	h := start(t)
	conn := h.connect(t)
	var stream []byte
	want := map[string]bool{"a": true, "b": true, "c": true}
	for id := range want {
		payload, _ := json.Marshal(request(id, "user.create", object{"username": "test"}))
		stream = append(stream, frame(payload)...)
	}
	for _, part := range [][]byte{stream[:2], stream[2:50], stream[50:]} {
		if _, err := conn.Write(part); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for range 3 {
		got := receive(t, conn)
		id, _ := got["id"].(string)
		if !want[id] {
			t.Fatalf("unexpected or repeated id: %v", got)
		}
		delete(want, id)
	}
}

func TestNotImplementedOperation(t *testing.T) {
	t.Parallel()
	h := start(t)
	conn := h.connect(t)
	send(t, conn, request("1", "user.create", object{"username": "test"}))
	got := receive(t, conn)
	errorText, _ := got["error"].(string)
	if got["ok"] != false || !strings.HasPrefix(errorText, "user.create not implemented on ") {
		t.Fatalf("unexpected response: %v", got)
	}
}

func TestServiceRestartFailureIsReportedAndAudited(t *testing.T) {
	t.Parallel()
	h := start(t)
	conn := h.connect(t)
	send(t, conn, request("r1", "service.restart", object{"service": missingService}))
	got := receive(t, conn)
	errorText, _ := got["error"].(string)
	if got["id"] != "r1" || got["ok"] != false || errorText == "" {
		t.Fatalf("unexpected response: %v", got)
	}

	content, err := os.ReadFile(h.audit)
	if err != nil {
		t.Fatal(err)
	}
	var line object
	if err := json.Unmarshal(content, &line); err != nil {
		t.Fatalf("expected one audit line: %v\n%s", err, content)
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", line["timestamp"].(string)); err != nil {
		t.Error(err)
	}
	identity, _ := line["identity"].(object)
	if line["requestId"] != "r1" || line["operationType"] != "service.restart" ||
		line["outcome"] != "error" || line["detail"] != errorText || identity["username"] != "test" {
		t.Fatalf("unexpected audit line: %v", line)
	}
}

// Un finto systemctl nel PATH verifica gli argomenti senza riavviare nulla. La
// chiave "Service" in più non deve sostituire quella validata.
func TestServiceRestartSuccess(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("needs a fake systemctl")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\necho \"$#:$*\"\n"
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h := start(t, "PATH="+dir+":"+os.Getenv("PATH"))
	conn := h.connect(t)
	send(t, conn, request("ok", "service.restart", object{"service": "php8.3-fpm", "Service": "sshd"}))
	got := receive(t, conn)
	result, _ := got["result"].(object)
	if got["ok"] != true || result["stdout"] != "2:restart php8.3-fpm" {
		t.Fatalf("unexpected response: %v", got)
	}
}
