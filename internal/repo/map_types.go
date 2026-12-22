package repo

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"Vendetta_admin/internal/domain"
)

// MapTypes — типы карт из лобби и счётчики уведомлений о них.
type MapTypes struct{ pool *pgxpool.Pool }

func NewMapTypes(pool *pgxpool.Pool) *MapTypes { return &MapTypes{pool: pool} }

const mapTypeColumns = `id, title, speed, scenario_id, quota, remaining, last_seen, hunt`

func scanMapTypes(rows pgx.Rows, err error) ([]domain.MapType, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.MapType, error) {
		var t domain.MapType
		err := row.Scan(&t.ID, &t.Title, &t.Speed, &t.ScenarioID, &t.Quota, &t.Remaining, &t.LastSeen, &t.Hunt)
		return t, err
	})
}

// Sync заводит незнакомые типы, отмечает встреченные и отдаёт их вместе
// со счётчиками. Повторов в types быть не должно: одну строку дважды
// за запрос база не обновляет.
func (r *MapTypes) Sync(ctx context.Context, types []domain.MapType, at time.Time) ([]domain.MapType, error) {
	if len(types) == 0 {
		return nil, nil
	}
	titles, speeds, scenarios := typeArrays(types)
	return scanMapTypes(r.pool.Query(ctx,
		`INSERT INTO supremacy_map_types (title, speed, scenario_id, first_seen, last_seen)
		 SELECT u.title, u.speed, u.scenario_id, $4::timestamptz, $4::timestamptz
		   FROM unnest($1::text[], $2::int[], $3::text[]) AS u (title, speed, scenario_id)
		 ON CONFLICT (title, speed) DO UPDATE SET
		     scenario_id = EXCLUDED.scenario_id,
		     last_seen = EXCLUDED.last_seen
		 RETURNING `+mapTypeColumns, titles, speeds, scenarios, at))
}

// typeArrays раскладывает типы по столбцам для unnest.
func typeArrays(types []domain.MapType) (titles []string, speeds []int32, scenarios []string) {
	for _, t := range types {
		titles = append(titles, t.Title)
		speeds = append(speeds, int32(t.Speed))
		scenarios = append(scenarios, t.ScenarioID)
	}
	return titles, speeds, scenarios
}

// Seed заводит карты справочника. Уже известные не трогает: у них свои
// счётчики и галочки.
func (r *MapTypes) Seed(ctx context.Context, types []domain.MapType) error {
	titles, speeds, scenarios := typeArrays(types)
	_, err := r.pool.Exec(ctx,
		`INSERT INTO supremacy_map_types (title, speed, scenario_id, first_seen, last_seen)
		 SELECT u.title, u.speed, u.scenario_id, now(), now()
		   FROM unnest($1::text[], $2::int[], $3::text[]) AS u (title, speed, scenario_id)
		 ON CONFLICT (title, speed) DO NOTHING`, titles, speeds, scenarios)
	return err
}

// Spend списывает одно уведомление и говорит, сколько осталось. Ниже нуля
// счётчик не уходит: рут мог обнулить его, пока сообщение отправлялось.
func (r *MapTypes) Spend(ctx context.Context, id int64) (int, error) {
	var left int
	err := r.pool.QueryRow(ctx,
		`UPDATE supremacy_map_types SET remaining = greatest(remaining - 1, 0)
		  WHERE id = $1 RETURNING remaining`, id).Scan(&left)
	return left, err
}

// List — все типы: сначала те, о которых ещё ждут сообщений.
func (r *MapTypes) List(ctx context.Context) ([]domain.MapType, error) {
	return scanMapTypes(r.pool.Query(ctx,
		`SELECT `+mapTypeColumns+` FROM supremacy_map_types
		  ORDER BY remaining > 0 DESC, lower(title), speed`))
}

// SetNotices ставит счётчик заново. false — такого типа нет.
func (r *MapTypes) SetNotices(ctx context.Context, id int64, n int, by int64) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE supremacy_map_types
		    SET quota = $2, remaining = $2, updated_at = now(), updated_by = $3
		  WHERE id = $1`, id, n, by)
	return tag.RowsAffected() > 0, err
}

// SetHunt решает, искать ли игроков на картах этого типа. false — типа нет.
func (r *MapTypes) SetHunt(ctx context.Context, id int64, on bool, by int64) (bool, error) {
	tag, err := r.pool.Exec(ctx,
		`UPDATE supremacy_map_types SET hunt = $2, updated_at = now(), updated_by = $3
		  WHERE id = $1`, id, on, by)
	return tag.RowsAffected() > 0, err
}

// SetHuntAll ставит или снимает галочку сразу у всех типов.
func (r *MapTypes) SetHuntAll(ctx context.Context, on bool, by int64) error {
	_, err := r.pool.Exec(ctx,
		`UPDATE supremacy_map_types SET hunt = $1, updated_at = now(), updated_by = $2
		  WHERE hunt <> $1`, on, by)
	return err
}

// HuntSkipped — типы карт, где игроков не ищем.
func (r *MapTypes) HuntSkipped(ctx context.Context) (map[domain.MapTypeKey]bool, error) {
	types, err := scanMapTypes(r.pool.Query(ctx,
		`SELECT `+mapTypeColumns+` FROM supremacy_map_types WHERE NOT hunt`))
	if err != nil {
		return nil, err
	}
	out := make(map[domain.MapTypeKey]bool, len(types))
	for _, t := range types {
		out[t.MapTypeKey] = true
	}
	return out, nil
}

// Forget убирает типы, которых давно нет в лобби и о которых не ждут вестей.
// Снятую галочку поиска бережёт: вернись тип в лобби, она встала бы снова.
// Карты справочника остаются всегда.
func (r *MapTypes) Forget(ctx context.Context, before time.Time) (int64, error) {
	titles, speeds, _ := typeArrays(domain.CatalogTypes())
	tag, err := r.pool.Exec(ctx,
		`DELETE FROM supremacy_map_types t
		  WHERE last_seen < $1 AND remaining = 0 AND hunt
		    AND NOT EXISTS (SELECT 1 FROM unnest($2::text[], $3::int[]) AS c (title, speed)
		                     WHERE c.title = t.title AND c.speed = t.speed)`, before, titles, speeds)
	return tag.RowsAffected(), err
}
