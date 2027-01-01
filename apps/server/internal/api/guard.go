package api

import (
	"crypto/sha256"
	"net/netip"
	"sync"
	"time"
)

const (
	blockFor = 5 * time.Minute
	// perClient errori sullo stesso account bloccano solo chi li ha fatti
	perClient = 5
	// perAccount errori da qualunque indirizzo bloccano i browser da cui non si è
	// mai entrati: chi è già entrato da lì può farlo ancora
	perAccount = 30
)

// guard conta i tentativi di accesso falliti. Sta in memoria: un riavvio lo azzera.
type guard struct {
	mu      sync.Mutex
	entries map[[32]byte]attempts
}

type attempts struct {
	count int
	until time.Time
}

type attemptKey struct {
	id  [32]byte
	max int
}

// key non conserva il testo: lo sceglie chi chiama e può essere enorme.
func key(max int, parts ...string) attemptKey {
	text := ""
	for _, part := range parts {
		text += part + "\x00"
	}
	return attemptKey{sha256.Sum256([]byte(text)), max}
}

// take conta un tentativo prima di verificarlo, così molti insieme non superano
// il limite. Se non è ammesso restituisce quanto aspettare.
func (g *guard) take(keys ...attemptKey) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	if g.entries == nil {
		g.entries = map[[32]byte]attempts{}
	}
	if len(g.entries) > 10_000 {
		for id, entry := range g.entries {
			if now.After(entry.until) {
				delete(g.entries, id)
			}
		}
	}
	for _, k := range keys {
		if entry := g.entries[k.id]; entry.count >= k.max && now.Before(entry.until) {
			return entry.until.Sub(now)
		}
	}
	for _, k := range keys {
		entry := g.entries[k.id]
		if !now.Before(entry.until) {
			entry.count = 0
		}
		g.entries[k.id] = attempts{entry.count + 1, now.Add(blockFor)}
	}
	return 0
}

// refund toglie un tentativo che non era sbagliato.
func (g *guard) refund(keys ...attemptKey) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, k := range keys {
		if entry, ok := g.entries[k.id]; ok && entry.count > 0 {
			entry.count--
			g.entries[k.id] = entry
		}
	}
}

func (g *guard) reset(k attemptKey) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.entries, k.id)
}

// network è ciò che conta come un solo client: con IPv6 ognuno ha almeno una /64.
func network(ip string) string {
	address, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	address = address.Unmap().WithZone("")
	if address.Is6() {
		if prefix, err := address.Prefix(64); err == nil {
			return prefix.String()
		}
	}
	return address.String()
}
