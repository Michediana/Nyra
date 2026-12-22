// Package protocol è il lato Go di @nyra/protocol: framing e validazione.
package protocol

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
)

// MaxFrameLength deve restare allineato a maxFrameLength in internal/agentclient del server.
const MaxFrameLength = 8 * 1024 * 1024

// ReadFrame legge un frame [4 byte big-endian][payload]. Restituisce io.EOF
// solo se la connessione si chiude tra un frame e l'altro.
func ReadFrame(r io.Reader) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint32(header[:])
	if length > MaxFrameLength {
		return nil, fmt.Errorf("declared frame length %d exceeds maximum (%d)", length, MaxFrameLength)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, fmt.Errorf("truncated frame: %w", err)
	}
	return payload, nil
}

func EncodeFrame(message any) ([]byte, error) {
	payload, err := json.Marshal(message)
	if err != nil {
		return nil, err
	}
	if len(payload) > MaxFrameLength {
		return nil, fmt.Errorf("frame payload of %d bytes exceeds maximum (%d)", len(payload), MaxFrameLength)
	}
	frame := make([]byte, 4, 4+len(payload))
	binary.BigEndian.PutUint32(frame, uint32(len(payload)))
	return append(frame, payload...), nil
}
