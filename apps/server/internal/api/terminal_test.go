package api

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func readFrame(conn net.Conn) []byte {
	var length uint32
	if binary.Read(conn, binary.BigEndian, &length) != nil {
		return nil
	}
	content := make([]byte, length)
	io.ReadFull(conn, content)
	return content
}

// Il finto agent rimanda indietro ciò che riceve, senza frame.
func TestSiteTerminal(t *testing.T) {
	listener := listenAgent(t)
	defer listener.Close()
	closed := make(chan struct{}, 1)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var request agentRequest
				json.Unmarshal(readFrame(conn), &request)
				response := map[string]any{"id": request.ID, "ok": true, "result": nil}
				if request.Operation.Type != "site.terminal" || request.Operation.Payload["domain"] != "a.test" {
					response = map[string]any{"id": request.ID, "ok": false, "error": "sito non trovato"}
				}
				out, _ := json.Marshal(response)
				binary.Write(conn, binary.BigEndian, uint32(len(out)))
				conn.Write(append(out, "pronto"...)) // l'output può arrivare insieme alla risposta
				for {
					message := readFrame(conn)
					if message == nil {
						break
					}
					conn.Write(message)
				}
				if response["ok"] == true {
					closed <- struct{}{}
				}
			}()
		}
	}()

	c, _ := start(t)
	c.expect(401, "GET", "/api/terminal/ws?domain=a.test", "")
	c.expect(200, "POST", "/api/setup", credentials)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	open := func(domain string) *websocket.Conn {
		socket, _, err := websocket.Dial(ctx, c.base+"/api/terminal/ws?domain="+domain, &websocket.DialOptions{HTTPClient: c.http})
		if err != nil {
			t.Fatal(err)
		}
		return socket
	}
	receive := func(socket *websocket.Conn, want string) {
		t.Helper()
		got := ""
		for !strings.Contains(got, want) {
			_, content, err := socket.Read(ctx)
			if err != nil {
				t.Fatalf("ricevuto %q invece di %q: %v", got, want, err)
			}
			got += string(content)
		}
	}

	socket := open("a.test")
	receive(socket, "pronto")
	input := `{"type":"input","data":"ls\r"}`
	if err := socket.Write(ctx, websocket.MessageText, []byte(input)); err != nil {
		t.Fatal(err)
	}
	receive(socket, input)
	socket.Close(websocket.StatusNormalClosure, "")
	select {
	case <-closed:
	case <-ctx.Done():
		t.Error("la sessione con l'agent resta aperta")
	}

	refused := open("b.test")
	receive(refused, "sito non trovato")
	if _, _, err := refused.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Errorf("chiusura inattesa: %v", err)
	}
}
