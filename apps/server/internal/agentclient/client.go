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
	"net"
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
	conn, result, err := open(ctx, identity, opType, payload, contents...)
	if err != nil {
		return nil, err
	}
	conn.Close()
	return result, nil
}

// OpenSession lascia aperta la connessione, che dopo la risposta è di chi chiama:
// in uscita vuole frame (WriteFrame), in ingresso arrivano byte senza frame.
func OpenSession(ctx context.Context, identity Identity, opType string, payload map[string]any) (net.Conn, error) {
	conn, _, err := open(ctx, identity, opType, payload)
	return conn, err
}

// WriteFrame scrive un frame [4 byte big-endian][contenuto].
func WriteFrame(conn net.Conn, content []byte) error {
	header := binary.BigEndian.AppendUint32(nil, uint32(len(content)))
	if _, err := conn.Write(header); err != nil {
		return err
	}
	_, err := conn.Write(content)
	return err
}

// open restituisce la connessione solo se l'operazione è riuscita.
func open(ctx context.Context, identity Identity, opType string, payload map[string]any, contents ...[]byte) (_ net.Conn, _ json.RawMessage, err error) {
	id := rand.Text()
	body, err := json.Marshal(request{id, identity, operation{opType, payload}})
	if err != nil {
		return nil, nil, err
	}
	frames := append([][]byte{body}, contents...)
	for _, frame := range frames {
		if len(frame) > maxFrameLength {
			return nil, nil, ErrTooLarge
		}
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := dial(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			conn.Close()
		}
	}()
	// chiudere la connessione sblocca letture e scritture se il browser se ne va
	defer context.AfterFunc(ctx, func() { conn.Close() })()

	for _, frame := range frames {
		if err := WriteFrame(conn, frame); err != nil {
			return nil, nil, err
		}
	}
	var header [4]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return nil, nil, fmt.Errorf("risposta dell'agent: %w", err)
	}
	length := binary.BigEndian.Uint32(header[:])
	if length > maxFrameLength {
		return nil, nil, fmt.Errorf("risposta dell'agent di %d byte, oltre il massimo", length)
	}
	reply := make([]byte, length)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return nil, nil, fmt.Errorf("risposta dell'agent: %w", err)
	}

	var response struct {
		ID     string          `json:"id"`
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	if err := json.Unmarshal(reply, &response); err != nil {
		return nil, nil, fmt.Errorf("risposta dell'agent: %w", err)
	}
	if !response.OK {
		// a una richiesta non valida l'agent risponde senza ripeterne l'id
		return nil, nil, &OperationError{Message: response.Error, Invalid: response.ID != id}
	}
	return conn, response.Result, nil
}
