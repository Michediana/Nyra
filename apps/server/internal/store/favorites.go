package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// Favorite è un file o una cartella che un utente vuole avere a portata di mano.
type Favorite struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Type string `json:"type"` // directory o file
}

// Favorites sono nell'ordine scelto dall'utente.
func (s *Store) Favorites(ctx context.Context, userID string) ([]Favorite, error) {
	var items string
	err := s.db.QueryRowContext(ctx, `SELECT items FROM file_favorites WHERE user_id = ?`, userID).Scan(&items)
	if errors.Is(err, sql.ErrNoRows) {
		return []Favorite{}, nil
	}
	if err != nil {
		return nil, err
	}
	favorites := []Favorite{}
	return favorites, json.Unmarshal([]byte(items), &favorites)
}

func (s *Store) SetFavorites(ctx context.Context, userID string, favorites []Favorite) error {
	items, err := json.Marshal(favorites)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO file_favorites (user_id, items) VALUES (?, ?)
		ON CONFLICT (user_id) DO UPDATE SET items = excluded.items`, userID, string(items))
	return err
}
