package domain

import (
	"strings"
	"time"
)

// MaxMapNotices — больше уведомлений за раз на один тип карты не поставить:
// опечатка в лишний ноль не должна завалить общий чат.
const MaxMapNotices = 1000

// MapTypeTTL — сколько помним тип, который в лобби больше не появляется
// и уведомлений о котором никто не ждёт.
const MapTypeTTL = 30 * 24 * time.Hour

// MapTypeKey — что отличает один тип карты от другого. Скорость отдельно
// от названия: у x1 и x4 разные игроки, и ждут их порознь.
type MapTypeKey struct {
	Title string
	Speed int
}

// MapType — тип карты и счётчик уведомлений о новых партиях.
type MapType struct {
	ID int64
	MapTypeKey
	ScenarioID string
	// Quota — сколько уведомлений поставил рут, Remaining — сколько осталось.
	Quota     int
	Remaining int
	LastSeen  time.Time
	// Hunt — искать ли игроков на картах этого типа.
	Hunt bool
}

// playerGamePrefix — так игра называет партии, созданные игроками.
const playerGamePrefix = "Game of "

// MapTypeTitle — название типа по названию партии. Партии игроков
// («Game of LilDark») сводятся в один тип: иначе каждая была бы своим.
func MapTypeTitle(title string) string {
	title = strings.TrimSpace(title)
	if len(title) > len(playerGamePrefix) && strings.EqualFold(title[:len(playerGamePrefix)], playerGamePrefix) {
		return playerGamePrefix + "…"
	}
	return title
}
