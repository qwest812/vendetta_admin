-- +goose Up
-- У поиска игроков теперь свои языки лобби. Начинает он с тех же, что были
-- общими: после обновления поиск идёт там же, где шёл.
INSERT INTO app_settings (key, value, updated_at, updated_by)
SELECT 'hunt_langs', value, updated_at, updated_by FROM app_settings WHERE key = 'lobby_langs'
ON CONFLICT (key) DO NOTHING;

-- +goose Down
DELETE FROM app_settings WHERE key IN ('hunt_langs', 'hunt_watch');
