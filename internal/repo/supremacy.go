package repo

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// SupremacyGames помнит игры, которые воркер уже видел в лобби, чтобы
// не рассказывать про них второй раз — и после перезапуска тоже.
type SupremacyGames struct{ pool *pgxpool.Pool }

func NewSupremacyGames(pool *pgxpool.Pool) *SupremacyGames {
	return &SupremacyGames{pool: pool}
}

// Seen отбирает из переданных ID те, которые уже встречались.
func (r *SupremacyGames) Seen(ctx context.Context, gameIDs []string) (map[string]bool, error) {
	seen := make(map[string]bool, len(gameIDs))
	if len(gameIDs) == 0 {
		return seen, nil
	}

	rows, err := r.pool.Query(ctx,
		`SELECT game_id FROM supremacy_seen_games WHERE game_id = ANY($1)`, gameIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		seen[id] = true
	}
	return seen, rows.Err()
}

// Mark запоминает игры (номер → название). Уже известным освежает время —
// не чаще раза в час, чтобы не переписывать всё лобби каждую минуту.
func (r *SupremacyGames) Mark(ctx context.Context, games map[string]string, at time.Time) error {
	if len(games) == 0 {
		return nil
	}
	ids := make([]string, 0, len(games))
	titles := make([]string, 0, len(games))
	for id, title := range games {
		ids = append(ids, id)
		titles = append(titles, title)
	}
	_, err := r.pool.Exec(ctx,
		`INSERT INTO supremacy_seen_games AS s (game_id, title, reported_at)
		 SELECT u.id, u.title, $3::timestamptz FROM unnest($1::text[], $2::text[]) AS u (id, title)
		 ON CONFLICT (game_id) DO UPDATE SET reported_at = EXCLUDED.reported_at
		  WHERE s.reported_at < EXCLUDED.reported_at - interval '1 hour'`, ids, titles, at)
	return err
}

// Forget выметает записи старше указанного момента.
func (r *SupremacyGames) Forget(ctx context.Context, olderThan time.Time) (int64, error) {
	tag, err := r.pool.Exec(ctx,
		`DELETE FROM supremacy_seen_games WHERE reported_at < $1`, olderThan)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
