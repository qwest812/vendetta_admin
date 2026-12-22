package supremacy

// Поиск игроков в лобби. Рут отмечает игрока, и воркер раз в несколько
// минут смотрит составы открытых партий: как только искомый окажется
// в одной из них, в телеграм уходит сообщение — кто и в какой партии.
//
// Состава в самом списке лобби нет, поэтому на каждую открытую партию —
// свой запрос к сайту (getGame). Открытых партий немного (десяток-другой),
// и чаще раза в десять минут не ходим: это просьба пользователя, и сайт
// наказывает за частоту. Когда искать некого, в лобби не ходим вовсе.
//
// Страну игра называет только в состоянии партии, поэтому за ней — один
// заход наблюдателем, и только когда игрок нашёлся. Входом в партию это
// не считается, и партия про такой заход не знает.

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"Vendetta_admin/internal/domain"
)

// HuntStore — кого ищем и где уже нашли.
type HuntStore interface {
	Targets(ctx context.Context) ([]domain.HuntTarget, error)
	Seen(ctx context.Context, targetID int64, gameID string) (bool, error)
	Record(ctx context.Context, h domain.HuntHit) error
	// Watched — кого ещё высматривать для личных списков врагов, Sighted —
	// где их заметили. В телеграм это не уходит: списки личные.
	Watched(ctx context.Context) ([]string, error)
	Sighted(ctx context.Context, list []domain.Sighting, at time.Time) error
}

// HuntMaps — на каких типах карт игроков не ищем. Галочки общие на всех,
// кого ищем.
type HuntMaps interface {
	HuntSkipped(ctx context.Context) (map[domain.MapTypeKey]bool, error)
}

// HuntSwitch — рубильник поиска игроков.
type HuntSwitch interface {
	HuntWatchEnabled(ctx context.Context) (bool, error)
}

// HuntNotifier — куда сообщать о находке. В бою это телеграм.
type HuntNotifier interface {
	NotifyHunt(ctx context.Context, hit domain.HuntHit, g Game) error
}

// huntClient — что поиску нужно от игры. Интерфейс ради тестов.
type huntClient interface {
	OpenGames(ctx context.Context) ([]Game, error)
	Game(ctx context.Context, gameID string) (*Game, []GameLogin, error)
	ObserveGame(ctx context.Context, gameID string) (*GameState, error)
}

// Hunter — воркер поиска.
type Hunter struct {
	client huntClient
	store  HuntStore
	notify HuntNotifier // nil — только в лог
	log    *slog.Logger
	maps   HuntMaps // nil — смотрим все карты
	gate   HuntSwitch
	lobby  *LobbySnapshot

	every time.Duration
	// pause — между запросами состава партий: торопиться некуда.
	pause time.Duration
	now   func() time.Time
}

func NewHunter(c huntClient, store HuntStore, notify HuntNotifier, every time.Duration, log *slog.Logger) *Hunter {
	return &Hunter{client: c, store: store, notify: notify, log: log,
		every: every, pause: time.Second, now: time.Now}
}

// Limit ограничивает поиск отмеченными типами карт.
func (h *Hunter) Limit(m HuntMaps) { h.maps = m }

// Gate подключает рубильник.
func (h *Hunter) Gate(s HuntSwitch) { h.gate = s }

// Publish подключает снимок лобби: страница показывает по нему, сколько
// партий было в прошлом проходе и чем он не удался.
func (h *Hunter) Publish(l *LobbySnapshot) { h.lobby = l }

// Run крутится до отмены контекста.
func (h *Hunter) Run(ctx context.Context) {
	h.log.Info("поиск игроков в лобби запущен", "проверка", h.every)

	ticker := time.NewTicker(h.every)
	defer ticker.Stop()

	for {
		if err := h.tick(ctx); err != nil && ctx.Err() == nil {
			h.log.Warn("поиск игроков в лобби", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (h *Hunter) tick(ctx context.Context) error {
	if h.gate != nil {
		// Не прочитался — пропускаем проход: выключают поиск, когда сайт
		// косится на аккаунт, и лишний обход тут хуже опоздания.
		if on, err := h.gate.HuntWatchEnabled(ctx); err != nil || !on {
			return err
		}
	}
	// В лобби ходим только ради искомых рута. Врагов из личных списков
	// отмечаем попутно, но ради них одних обход не затеваем: лишние
	// запросы к сайту с общего аккаунта — повод для бана.
	targets, err := h.store.Targets(ctx)
	if err != nil || len(targets) == 0 {
		return err
	}
	watched, err := h.store.Watched(ctx)
	if err != nil {
		return err
	}
	want := make(map[string]domain.HuntTarget, len(targets))
	for _, t := range targets {
		want[t.SiteUserID] = t
	}
	watch := make(map[string]bool, len(watched))
	for _, id := range watched {
		watch[id] = true
	}
	var sightings []domain.Sighting
	// Отметки пишутся одним запросом в конце прохода — и при отмене тоже:
	// замеченное до неё уже правда.
	defer func() {
		if err := h.store.Sighted(context.WithoutCancel(ctx), sightings, h.now()); err != nil {
			h.log.Error("поиск игроков: отметки в лобби", "err", err)
		}
	}()

	// Галочки не прочитались — проход пропускаем: обойти всё лобби
	// «на всякий случай» и есть то, от чего они берегут.
	var skip map[domain.MapTypeKey]bool
	if h.maps != nil {
		if skip, err = h.maps.HuntSkipped(ctx); err != nil {
			return err
		}
	}

	open, err := h.client.OpenGames(ctx)
	if h.lobby != nil && ctx.Err() == nil {
		h.lobby.fail(err)
	}
	var partial *LobbyPartial
	if errors.As(err, &partial) {
		h.log.Warn("поиск игроков: лобби ответило не целиком", "err", err)
	} else if err != nil {
		return err
	}
	games := make([]Game, 0, len(open))
	all := make([]Game, 0, len(open))
	for _, g := range open {
		if skipped(g.Title) {
			continue
		}
		all = append(all, g)
		if !skip[g.MapType()] {
			games = append(games, g)
		}
	}
	if h.lobby != nil {
		h.lobby.set(all, h.now())
	}
	for i, g := range games {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if i > 0 && h.pause > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(h.pause):
			}
		}
		// Одна партия не ответила — остальные всё равно смотрим.
		game, logins, err := h.client.Game(ctx, g.GameID)
		if err != nil {
			h.log.Warn("поиск игроков: состав партии", "gameID", g.GameID, "err", err)
			continue
		}
		if game == nil {
			game = &g
		}
		for _, l := range logins {
			if !l.Known() {
				continue
			}
			if t, ok := want[l.SiteUserID]; ok {
				h.found(ctx, t, l, *game)
			}
			if watch[l.SiteUserID] {
				sightings = append(sightings, domain.Sighting{SiteUserID: l.SiteUserID,
					GameID: game.GameID, Title: game.Title, Login: l.Login})
			}
		}
	}
	return nil
}

// found сообщает о находке, если о ней ещё не сообщали. Отметка ставится
// только после того, как сообщение ушло: не ушло — скажем на следующем
// проходе.
func (h *Hunter) found(ctx context.Context, t domain.HuntTarget, l GameLogin, g Game) {
	seen, err := h.store.Seen(ctx, t.ID, g.GameID)
	if err != nil {
		h.log.Error("поиск игроков: база", "err", err)
		return
	}
	if seen {
		return
	}

	hit := domain.HuntHit{
		TargetID: t.ID, SiteUserID: t.SiteUserID, Nickname: l.Login,
		GameID: g.GameID, Title: g.Title, Nation: h.nation(ctx, g.GameID, t.SiteUserID),
		FoundAt: h.now(),
	}
	if hit.Nickname == "" {
		hit.Nickname = t.Nickname
	}

	if h.notify != nil {
		if err := h.notify.NotifyHunt(ctx, hit, g); err != nil {
			h.log.Warn("поиск игроков: сообщение не ушло", "gameID", g.GameID, "игрок", hit.Nickname, "err", err)
			return
		}
	}
	if err := h.store.Record(ctx, hit); err != nil {
		h.log.Error("поиск игроков: запись находки", "err", err)
		return
	}
	h.log.Info("игрок найден в лобби", "игрок", hit.Nickname, "gameID", g.GameID,
		"партия", g.Title, "страна", hit.Nation)
}

// nation — за какую страну игрок в партии. Не вышло узнать — пусто:
// сообщение нужнее страны.
func (h *Hunter) nation(ctx context.Context, gameID, siteUserID string) string {
	st, err := h.client.ObserveGame(ctx, gameID)
	if err != nil {
		h.log.Warn("поиск игроков: страна не узналась", "gameID", gameID, "err", err)
		return ""
	}
	for _, p := range st.Players {
		if p.SiteUserID == siteUserID {
			return p.Nation
		}
	}
	return ""
}
