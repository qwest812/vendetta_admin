-- +goose Up
-- На каких типах карт искать игроков: состав партии сайт отдаёт отдельным
-- запросом, и ненужные карты незачем спрашивать. Галочка одна на всех, кого
-- ищем. Новый тип начинает включённым: лучше лишний запрос, чем пропуск.
ALTER TABLE supremacy_map_types ADD COLUMN hunt BOOLEAN NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE supremacy_map_types DROP COLUMN hunt;
