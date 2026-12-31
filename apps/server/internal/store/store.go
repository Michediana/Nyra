// Package store contiene utenti, sessioni e storico delle risorse, su SQLite.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	// SessionLifetime è la durata di una sessione dall'ultimo rinnovo.
	SessionLifetime = 7 * 24 * time.Hour

	maxFailedLogins = 5
	lockout         = 5 * time.Minute
)

var ErrNotFound = errors.New("not found")

type User struct {
	ID           string
	Username     string
	PasswordHash string
	Role         string
	TOTPSecret   string // vuoto se la 2FA non è mai stata configurata
	TOTPEnabled  bool
	FailedLogins int
	LockedUntil  time.Time
}

func (u *User) Locked() bool { return time.Now().Before(u.LockedUntil) }

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	query := url.Values{"_pragma": {
		"journal_mode(WAL)",
		"foreign_keys(1)",
		"busy_timeout(5000)",
		"cache_size(-512)", // KiB: il database è minuscolo, la cache predefinita è di 2 MiB
	}}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()+"?"+query.Encode())
	if err != nil {
		return nil, err
	}
	// ogni connessione SQLite ha la propria cache: una basta, e serializza le scritture
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrazione del database: %w", err)
	}
	return &Store{db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

//go:embed migrations/*.sql
var migrationFiles embed.FS

// migrations è in ordine di applicazione. I timestamp sono quelli assegnati da
// Drizzle, che usava la stessa tabella di controllo: così i database creati
// dalla versione Node del server non vengono migrati due volte.
var migrations = []struct {
	file string
	when int64
}{
	{"0000_workable_mole_man.sql", 1783001648847},
	{"0001_odd_dracula.sql", 1783005832635},
	{"0002_file_favorites.sql", 1798416000000},
	{"0003_metrics.sql", 1798675200000},
}

func migrate(db *sql.DB) error {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS __drizzle_migrations (
		id INTEGER PRIMARY KEY AUTOINCREMENT, hash text NOT NULL, created_at numeric)`); err != nil {
		return err
	}
	var last int64
	if err := conn.QueryRowContext(ctx,
		`SELECT coalesce(max(created_at), 0) FROM __drizzle_migrations`).Scan(&last); err != nil {
		return err
	}

	// Le migrazioni ricreano le tabelle: con i vincoli attivi il DROP svuoterebbe
	// quelle collegate. Il PRAGMA non ha effetto dentro una transazione.
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys=OFF`); err != nil {
		return err
	}
	defer conn.ExecContext(ctx, `PRAGMA foreign_keys=ON`)

	for _, m := range migrations {
		if m.when <= last {
			continue
		}
		script, err := migrationFiles.ReadFile("migrations/" + m.file)
		if err != nil {
			return err
		}
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		for _, statement := range strings.Split(string(script), "--> statement-breakpoint") {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				tx.Rollback()
				return fmt.Errorf("%s: %w", m.file, err)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO __drizzle_migrations (hash, created_at) VALUES (?, ?)`,
			hashToken(string(script)), m.when); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- utenti

const userColumns = `u.id, u.username, u.password_hash, u.role, coalesce(u.totp_secret, ''),
	u.totp_enabled, u.failed_login_attempts, coalesce(u.locked_until, 0)`

func scanUser(row *sql.Row, extra ...any) (*User, error) {
	var u User
	var lockedUntil int64
	err := row.Scan(append([]any{&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.TOTPSecret,
		&u.TOTPEnabled, &u.FailedLogins, &lockedUntil}, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.LockedUntil = time.Unix(lockedUntil, 0)
	return &u, nil
}

func (s *Store) UserByName(ctx context.Context, username string) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx,
		`SELECT `+userColumns+` FROM users u WHERE u.username = ?`, username))
}

func (s *Store) HasUsers(ctx context.Context) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&exists)
	return exists, err
}

// CreateFirstAdmin crea l'utente solo se la tabella è vuota. Il controllo sta
// nella stessa query, così due setup contemporanei non creano due admin.
func (s *Store) CreateFirstAdmin(ctx context.Context, id, username, passwordHash string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, role, created_at)
		SELECT ?, ?, ?, 'admin', ? WHERE NOT EXISTS (SELECT 1 FROM users)`,
		id, username, passwordHash, time.Now().Unix())
	if err != nil {
		return false, err
	}
	created, err := result.RowsAffected()
	return created == 1, err
}

// RecordFailedLogin blocca l'account per qualche minuto dopo troppi tentativi.
func (s *Store) RecordFailedLogin(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET
		locked_until = CASE WHEN failed_login_attempts + 1 >= ?1 THEN ?2 ELSE locked_until END,
		failed_login_attempts = CASE WHEN failed_login_attempts + 1 >= ?1 THEN 0 ELSE failed_login_attempts + 1 END
		WHERE id = ?3`, maxFailedLogins, time.Now().Add(lockout).Unix(), userID)
	return err
}

func (s *Store) ResetFailedLogins(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE users SET failed_login_attempts = 0, locked_until = NULL WHERE id = ?`, userID)
	return err
}

// ------------------------------------------------------------------- 2FA

func (s *Store) SetTOTPSecret(ctx context.Context, userID, secret string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET totp_secret = ? WHERE id = ?`, secret, userID)
	return err
}

func (s *Store) EnableTOTP(ctx context.Context, userID string, recoveryCodes []string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET totp_enabled = 1 WHERE id = ?`, userID); err != nil {
			return err
		}
		// i codici di un'attivazione precedente non devono restare validi
		if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
			return err
		}
		for _, code := range recoveryCodes {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)`, userID, hashToken(code)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) DisableTOTP(ctx context.Context, userID string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`UPDATE users SET totp_secret = NULL, totp_enabled = 0 WHERE id = ?`, userID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID)
		return err
	})
}

// UseRecoveryCode consuma il codice: restituisce false se non esiste o è già usato.
func (s *Store) UseRecoveryCode(ctx context.Context, userID, code string) (bool, error) {
	result, err := s.db.ExecContext(ctx,
		`UPDATE recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`,
		time.Now().Unix(), userID, hashToken(code))
	if err != nil {
		return false, err
	}
	used, err := result.RowsAffected()
	return used > 0, err
}

// -------------------------------------------------------------- sessioni

// CreateSession restituisce il token da dare al browser. Nel database resta
// solo il suo hash: chi legge il file non può riusare le sessioni.
func (s *Store) CreateSession(ctx context.Context, userID, ip, userAgent string) (string, error) {
	now := time.Now()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, now.Unix()); err != nil {
		return "", err
	}
	token := rand.Text()
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions (id, user_id, data, ip, user_agent, created_at, expires_at)
		VALUES (?, ?, '{}', ?, ?, ?, ?)`,
		hashToken(token), userID, ip, userAgent, now.Unix(), now.Add(SessionLifetime).Unix())
	return token, err
}

// UserBySession restituisce anche la scadenza, per decidere se rinnovare.
func (s *Store) UserBySession(ctx context.Context, token string) (*User, time.Time, error) {
	var expires int64
	user, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+`, s.expires_at
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.id = ? AND s.expires_at > ?`,
		hashToken(token), time.Now().Unix()), &expires)
	return user, time.Unix(expires, 0), err
}

func (s *Store) RenewSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET expires_at = ? WHERE id = ?`,
		time.Now().Add(SessionLifetime).Unix(), hashToken(token))
	return err
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, hashToken(token))
	return err
}

func (s *Store) inTx(ctx context.Context, run func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // dopo il Commit non ha effetto
	if err := run(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func hashToken(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
