package supremacy

import (
	"math"
	"sync"
	"time"

	"Vendetta_admin/internal/domain"
)

// MapType — к какому типу карт относится партия.
func (g Game) MapType() domain.MapTypeKey {
	return domain.MapTypeKey{Title: domain.MapTypeTitle(g.Title), Speed: int(math.Round(g.Speed()))}
}

// LobbySnapshot — открытые партии по последнему опросу воркера. Страницы
// читают его, а не ходят в игру: поиск карт не стоит ни одного запроса.
type LobbySnapshot struct {
	mu    sync.RWMutex
	games []Game
	at    time.Time
	// err — чем не удался последний опрос; пусто — удался.
	err error
}

func (l *LobbySnapshot) set(games []Game, at time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.games, l.at = games, at
}

func (l *LobbySnapshot) fail(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.err = err
}

// Err — почему не удался последний опрос. nil — удался или ещё не было.
func (l *LobbySnapshot) Err() error {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.err
}

// Games отдаёт партии и время опроса; нулевое время — опроса ещё не было.
// Список общий на всех читателей, менять его нельзя.
func (l *LobbySnapshot) Games() ([]Game, time.Time) {
	if l == nil {
		return nil, time.Time{}
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.games, l.at
}
