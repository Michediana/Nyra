// Package terminal collega una shell a un WebSocket.
package terminal

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"runtime"

	"github.com/aymanbagabas/go-pty"
	"github.com/coder/websocket"

	"nyra/server/internal/agentclient"
)

type clientMessage struct {
	Type string `json:"type"`
	Data string `json:"data"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

func shell() (string, []string) {
	if runtime.GOOS == "windows" {
		if path := os.Getenv("COMSPEC"); path != "" {
			return path, nil
		}
		return "powershell.exe", nil
	}
	if path := os.Getenv("SHELL"); path != "" {
		return path, []string{"-l"}
	}
	return "/bin/bash", []string{"-l"}
}

// Relay collega il browser a una shell aperta dall'agent, a cui passa i messaggi
// così come sono. Ritorna quando una delle due parti si scollega.
func Relay(ctx context.Context, socket *websocket.Conn, session net.Conn) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer session.Close()
	socket.SetReadLimit(1 << 20) // testo incollato

	go func() {
		defer cancel()
		buffer := make([]byte, 8*1024)
		for {
			n, err := session.Read(buffer)
			if n > 0 && socket.Write(ctx, websocket.MessageBinary, buffer[:n]) != nil {
				return
			}
			if err != nil {
				socket.Close(websocket.StatusNormalClosure, "")
				return
			}
		}
	}()

	for {
		_, message, err := socket.Read(ctx)
		if err != nil || agentclient.WriteFrame(session, message) != nil {
			return
		}
	}
}

// Serve avvia la shell con l'utenza (non privilegiata) del server e ritorna
// quando la shell termina o il client si scollega.
func Serve(ctx context.Context, socket *websocket.Conn) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	socket.SetReadLimit(1 << 20) // testo incollato

	terminal, err := pty.New()
	if err != nil {
		socket.Close(websocket.StatusInternalError, "shell spawn failed")
		return err
	}
	defer terminal.Close()
	terminal.Resize(80, 24)

	path, args := shell()
	command := terminal.Command(path, args...)
	command.Dir, _ = os.UserHomeDir()
	command.Env = append(os.Environ(), "TERM=xterm-256color")
	if err := command.Start(); err != nil {
		socket.Close(websocket.StatusInternalError, "shell spawn failed")
		return fmt.Errorf("avvio di %s: %w", path, err)
	}

	exited := make(chan struct{})
	go func() {
		defer close(exited)
		command.Wait()
		code := -1
		if command.ProcessState != nil {
			code = command.ProcessState.ExitCode()
		}
		socket.Close(websocket.StatusNormalClosure, fmt.Sprintf("exit %d", code))
		cancel()
	}()

	go func() {
		buffer := make([]byte, 8*1024)
		for {
			n, err := terminal.Read(buffer)
			if n > 0 {
				// binario: un blocco può finire a metà di un carattere UTF-8
				if socket.Write(ctx, websocket.MessageBinary, buffer[:n]) != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	for {
		_, raw, err := socket.Read(ctx)
		if err != nil {
			break
		}
		var message clientMessage
		if json.Unmarshal(raw, &message) != nil {
			continue
		}
		switch message.Type {
		case "input":
			terminal.Write([]byte(message.Data))
		case "resize":
			if message.Cols >= 1 && message.Cols <= 500 && message.Rows >= 1 && message.Rows <= 300 {
				terminal.Resize(message.Cols, message.Rows)
			}
		}
	}

	socket.CloseNow()
	command.Process.Kill()
	<-exited
	return nil
}
