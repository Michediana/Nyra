// Package agentclient inoltra le operazioni all'agent privilegiato.
package agentclient

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	// maxFrameLength deve restare allineato a MaxFrameLength dell'agent.
	maxFrameLength = 8 * 1024 * 1024
	timeout        = 30 * time.Second
)

// ErrTooLarge: la richiesta non entra in un frame.
var ErrTooLarge = errors.New("richiesta troppo grande")

type Identity struct {
	UserID   string `json:"userId"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

// OperationError è un rifiuto dell'agent. Gli altri errori di Send indicano
// che l'agent non ha risposto.
type OperationError struct {
	Message string
	Invalid bool // la richiesta non rispetta lo schema
}

func (e *OperationError) Error() string { return e.Message }

type request struct {
	ID        string    `json:"id"`
	Identity  Identity  `json:"identity"`
	Operation operation `json:"operation"`
}

type operation struct {
	Type    string         `json:"type"`
	Payload map[string]any `json:"payload"`
}

// Send apre una connessione per richiesta, quindi la prima risposta è la nostra.
func Send(ctx context.Context, identity Identity, opType string, payload map[string]any) (json.RawMessage, error) {
	return send(ctx, identity, opType, payload)
}

// SendContent accoda alla richiesta un frame con il contenuto, anche vuoto.
func SendContent(ctx context.Context, identity Identity, opType string, payload map[string]any, content []byte) (json.RawMessage, error) {
	return send(ctx, identity, opType, payload, content)
}

func send(ctx context.Context, identity Identity, opType string, payload map[string]any, contents ...[]byte) (json.RawMessage, error) {
	id := rand.Text()
	body, err := json.Marshal(request{id, identity, operation{opType, payload}})
	if err != nil {
		return nil, err
	}
	frames := append([][]byte{body}, contents...)
	for _, frame := range frames {
		if len(frame) > maxFrameLength {
			return nil, ErrTooLarge
		}
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	// chiudere la connessione sblocca letture e scritture se il browser se ne va
	defer context.AfterFunc(ctx, func() { conn.Close() })()

	var header [4]byte
	for _, frame := range frames {
		binary.BigEndian.PutUint32(header[:], uint32(len(frame)))
		if _, err := conn.Write(header[:]); err != nil {
			return nil, err
		}
		if _, err := conn.Write(frame); err != nil {
			return nil, err
		}
	}
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return nil, fmt.Errorf("risposta dell'agent: %w", err)
	}
	length := binary.BigEndian.Uint32(header[:])
	if length > maxFrameLength {
		return nil, fmt.Errorf("risposta dell'agent di %d byte, oltre il massimo", length)
	}
	reply := make([]byte, length)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return nil, fmt.Errorf("risposta dell'agent: %w", err)
	}

	var response struct {
		ID     string          `json:"id"`
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	if err := json.Unmarshal(reply, &response); err != nil {
		return nil, fmt.Errorf("risposta dell'agent: %w", err)
	}
	if !response.OK {
		// a una richiesta non valida l'agent risponde senza ripeterne l'id
		return nil, &OperationError{Message: response.Error, Invalid: response.ID != id}
	}
	return response.Result, nil
}
