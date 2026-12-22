-- +goose Up
-- Типы карт, встреченные в лобби: название и скорость. Заводит их воркер
-- лобби сам, а рут ставит напротив типа, о скольких новых партиях сообщить
-- в телеграм. remaining убывает с каждым сообщением, quota помнит, сколько
-- поставили; ноль — о типе молчим, так начинает каждый новый тип.
--
-- scenario_id — номер сценария последней увиденной партии. Ни на что
-- не влияет: лежит затем, чтобы сверить, один ли он у одинаковых карт.
CREATE TABLE supremacy_map_types (
    id          BIGSERIAL PRIMARY KEY,
    title       TEXT        NOT NULL,
    speed       INTEGER     NOT NULL,
    scenario_id TEXT        NOT NULL DEFAULT '',
    quota       INTEGER     NOT NULL DEFAULT 0 CHECK (quota >= 0),
    remaining   INTEGER     NOT NULL DEFAULT 0 CHECK (remaining >= 0),
    first_seen  TIMESTAMPTZ NOT NULL,
    last_seen   TIMESTAMPTZ NOT NULL,
    updated_at  TIMESTAMPTZ,
    updated_by  BIGINT REFERENCES users (id) ON DELETE SET NULL,
    UNIQUE (title, speed)
);

-- +goose Down
DROP TABLE supremacy_map_types;
