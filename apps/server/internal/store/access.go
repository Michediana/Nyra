package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ------------------------------------------------- indirizzo del pannello

const entrySetting = "entry_path"

var entryPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// reservedEntries sono già pagine o cartelle del pannello.
var reservedEntries = []string{"app-icons", "webserver", "wordpress", "database", "firewall", "terminal"}

func ValidEntry(entry string) bool {
	return entryPattern.MatchString(entry) && !slices.Contains(reservedEntries, strings.ToLower(entry))
}

func NewEntry() string { return strings.ToLower(rand.Text()[:16]) } // 80 bit

// Entry è il percorso segreto che apre la pagina di accesso; vuoto se è libera.
func (s *Store) Entry(ctx context.Context) (string, error) { return s.setting(ctx, entrySetting) }

func (s *Store) SetEntry(ctx context.Context, entry string) error {
	if entry != "" && !ValidEntry(entry) {
		return errors.New("indirizzo non valido")
	}
	return s.setSetting(ctx, entrySetting, entry)
}

const (
	domainSetting      = "panel_domain"
	domainErrorSetting = "panel_domain_error"
)

// PanelDomain è il dominio del pannello, vuoto se non c'è, con l'errore
// dell'ultimo rinnovo del suo certificato.
func (s *Store) PanelDomain(ctx context.Context) (domain, failure string, err error) {
	if domain, err = s.setting(ctx, domainSetting); err == nil {
		failure, err = s.setting(ctx, domainErrorSetting)
	}
	return domain, failure, err
}

func (s *Store) SetPanelDomain(ctx context.Context, domain, failure string) error {
	return errors.Join(s.setSetting(ctx, domainSetting, domain), s.setSetting(ctx, domainErrorSetting, failure))
}

// setting è vuota se non è mai stata salvata.
func (s *Store) setting(ctx context.Context, name string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE name = ?`, name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

func (s *Store) setSetting(ctx context.Context, name, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (name, value) VALUES (?, ?)
		ON CONFLICT (name) DO UPDATE SET value = excluded.value`, name, value)
	return err
}

// ---------------------------------------------------------------- utenti

func (s *Store) Usernames(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT username FROM users ORDER BY created_at, username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// SetPassword fa uscire tutti i browser tranne quello di keep, se indicato, e
// dimentica quelli conosciuti: uno potrebbe essere di chi ha rubato la password.
func (s *Store) SetPassword(ctx context.Context, userID, passwordHash, keep string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, passwordHash, userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id <> ?`, userID, hashToken(keep)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM trusted_devices WHERE user_id = ?`, userID)
		return err
	})
}

// -------------------------------------------------------------- sessioni

type Session struct {
	ID        string `json:"id"` // l'hash del token, che non permette di entrare
	IP        string `json:"ip"`
	UserAgent string `json:"userAgent"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
	Current   bool   `json:"current"`
}

func (s *Store) Sessions(ctx context.Context, userID, token string) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, coalesce(ip, ''), coalesce(user_agent, ''), created_at, expires_at, id = ?
		FROM sessions WHERE user_id = ? AND expires_at > ? ORDER BY created_at DESC`,
		hashToken(token), userID, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := []Session{}
	for rows.Next() {
		var item Session
		if err := rows.Scan(&item.ID, &item.IP, &item.UserAgent, &item.CreatedAt, &item.ExpiresAt, &item.Current); err != nil {
			return nil, err
		}
		sessions = append(sessions, item)
	}
	return sessions, rows.Err()
}

func (s *Store) RevokeSession(ctx context.Context, userID, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id = ?`, userID, id)
	return err
}

func (s *Store) RevokeOtherSessions(ctx context.Context, userID, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id <> ?`, userID, hashToken(token))
	return err
}

// ---------------------------------------------------- browser conosciuti

// DeviceLifetime è per quanto un browser da cui si è entrati resta conosciuto.
const DeviceLifetime = 180 * 24 * time.Hour

// TrustDevice restituisce il token da lasciare al browser.
func (s *Store) TrustDevice(ctx context.Context, userID string) (string, error) {
	now := time.Now()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM trusted_devices WHERE expires_at < ?`, now.Unix()); err != nil {
		return "", err
	}
	token := rand.Text()
	_, err := s.db.ExecContext(ctx, `INSERT INTO trusted_devices (id, user_id, expires_at) VALUES (?, ?, ?)`,
		hashToken(token), userID, now.Add(DeviceLifetime).Unix())
	return token, err
}

func (s *Store) DeviceTrusted(ctx context.Context, userID, token string) (bool, error) {
	var trusted bool
	err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM trusted_devices WHERE id = ? AND user_id = ? AND expires_at > ?)`,
		hashToken(token), userID, time.Now().Unix()).Scan(&trusted)
	return trusted, err
}

// --------------------------------------------------------------- accessi

// LoginOK è l'unico esito riuscito; gli altri dicono cosa non andava.
const (
	LoginOK          = "ok"
	LoginPassword    = "password"
	LoginCode        = "code"
	LoginUnknownUser = "unknown"
	LoginBlocked     = "blocked"

	// riusciti e falliti si contano a parte: chi prova password non deve poter
	// far sparire dal registro un accesso riuscito
	keptLogins = 1000
)

type Login struct {
	At        int64  `json:"at"`
	Username  string `json:"username"`
	IP        string `json:"ip"`
	UserAgent string `json:"userAgent"`
	Outcome   string `json:"outcome"`
}

// RecordLogin con user nil non conserva il nome provato: spesso è una password
// scritta nel campo sbagliato.
func (s *Store) RecordLogin(ctx context.Context, user *User, login Login) error {
	var userID any
	login.Username = ""
	if user != nil {
		userID, login.Username = user.ID, user.Username
	}
	if len(login.UserAgent) > 300 {
		login.UserAgent = strings.ToValidUTF8(login.UserAgent[:300], "")
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO logins (at, user_id, username, ip, user_agent, outcome)
			VALUES (?, ?, ?, ?, ?, ?)`, time.Now().Unix(), userID, login.Username, login.IP, login.UserAgent, login.Outcome); err != nil {
			return err
		}
		ok := login.Outcome == LoginOK
		_, err := tx.ExecContext(ctx, `DELETE FROM logins WHERE (outcome = 'ok') = ?1 AND id <=
			(SELECT id FROM logins WHERE (outcome = 'ok') = ?1 ORDER BY id DESC LIMIT 1 OFFSET ?2)`, ok, keptLogins)
		return err
	})
}

// Logins restituisce gli ultimi accessi, di tutti se userID è vuoto: gli ultimi
// riusciti ci sono sempre, anche dopo molti tentativi falliti.
func (s *Store) Logins(ctx context.Context, userID string) ([]Login, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at, username, ip, user_agent, outcome FROM logins WHERE
		id IN (SELECT id FROM logins WHERE outcome = 'ok' AND (?1 = '' OR user_id = ?1) ORDER BY id DESC LIMIT 50) OR
		id IN (SELECT id FROM logins WHERE outcome <> 'ok' AND (?1 = '' OR user_id = ?1) ORDER BY id DESC LIMIT 50)
		ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	logins := []Login{}
	for rows.Next() {
		var item Login
		if err := rows.Scan(&item.At, &item.Username, &item.IP, &item.UserAgent, &item.Outcome); err != nil {
			return nil, err
		}
		logins = append(logins, item)
	}
	return logins, rows.Err()
}
