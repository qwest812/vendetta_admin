package supremacy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"Vendetta_admin/internal/domain"
)

// Notifier получает новую игру того типа, о котором рут ждёт вестей. В бою это
// TelegramNotifier; logNotifier остаётся запасным, когда телеграм не настроен.
type Notifier interface {
	Notify(ctx context.Context, g Game) error
}

// gameLister — то, что умеет отдавать лобби. Интерфейс нужен ради тестов,
// в бою сюда приходит *Client.
type gameLister interface {
	OpenGames(ctx context.Context) ([]Game, error)
}

// seenRetention — сколько помним игру после последней встречи в лобби.
// Срок с большим запасом: партия идёт месяцами и возвращается в лобби,
// как только в ней освободится место, а сообщать о ней второй раз нельзя.
const seenRetention = 180 * 24 * time.Hour

// skipTitles — что пропускаем всегда. Сравнение
// идёт по подстроке в нижнем регистре.
var skipTitles = []string{"tutorial"}

const (
	// heartbeatEvery — как часто подводить итог в Info. Печатать каждый опрос
	// — это строка в минуту ни о чём, а молчать совсем нельзя: по логу тогда
	// не отличить работающий воркер от намертво вставшего.
	heartbeatEvery = time.Hour

	// errorRepeatEvery — через сколько одинаковых подряд отказов повторить
	// жалобу. Игра лежит минутами, и без прореживания лог за это время
	// состоит из одной и той же строки.
	errorRepeatEvery = 10
)

// SeenStore помнит игры, которые уже встречались в лобби. Реализация на базе переживает
// перезапуск приложения; MemorySeenStore — нет, и годится разве что для тестов.
type SeenStore interface {
	// Seen отбирает из переданных ID те, которые уже встречались.
	Seen(ctx context.Context, gameIDs []string) (map[string]bool, error)
	// Mark запоминает игры (номер → название), а известным освежает время.
	Mark(ctx context.Context, games map[string]string, at time.Time) error
	// Forget выметает записи старше указанного момента.
	Forget(ctx context.Context, olderThan time.Time) (int64, error)
}

// MapTypeStore — типы карт и сколько уведомлений о каждом осталось.
type MapTypeStore interface {
	// Sync заводит незнакомые типы и отдаёт все переданные со счётчиками.
	Sync(ctx context.Context, types []domain.MapType, at time.Time) ([]domain.MapType, error)
	// Spend списывает одно уведомление и говорит, сколько осталось.
	Spend(ctx context.Context, id int64) (int, error)
}

// gameQueue — куда складывать увиденные партии для дальнейшего разбора.
// Сейчас это архив коалиций. Необязателен: без него воркер просто смотрит
// лобби, как и раньше.
type gameQueue interface {
	Enqueue(ctx context.Context, games []Game)
}

// Watcher раз в interval смотрит лобби и сообщает о новых играх тех типов,
// для которых рут оставил уведомления.
type Watcher struct {
	client   gameLister
	log      *slog.Logger
	notifier Notifier
	store    SeenStore
	types    MapTypeStore
	lobby    *LobbySnapshot
	queue    gameQueue
	gate     LobbySwitch
	langs    func(context.Context) []string
	interval time.Duration

	// now подменяется в тестах; в бою это time.Now.
	now func() time.Time

	// Всё дальнейшее принадлежит горутине Run и синхронизации не требует.

	// Сводка с прошлого heartbeat.
	stats    pollStats
	lastBeat time.Time

	// Отказы подряд: сколько их набралось и на чём именно, чтобы отличить
	// «всё та же ошибка» от новой.
	failures int
	lastFail string
	// known — языковые разделы, чьё лобби уже запомнено. Добавили новый —
	// первый его опрос проходит молча: всё, что там висит, появилось
	// не сейчас, и тратить на это уведомления нельзя.
	known map[string]bool
	// paused — рубильник был выключен на прошлом тике: в лог идёт только
	// смена состояния.
	paused bool
}

// pollStats копит то, о чём отчитывается heartbeat. Счётчики опросов и ошибок
// накопительные за период, а games/matched — снимок последнего опроса:
// складывать их бессмысленно, одна и та же игра попадала бы в сумму
// каждый тик.
type pollStats struct {
	polls    int
	fails    int
	reported int
	games    int
	matched  int
}

// NewWatcher создаёт воркер. О чём сообщать, решают счётчики в types.
// Пустой store означает кеш в памяти — он не переживёт перезапуск.
func NewWatcher(c gameLister, interval time.Duration, log *slog.Logger, n Notifier, store SeenStore, types MapTypeStore) *Watcher {
	if n == nil {
		// Ссылка должна быть той же, что и в телеграме, а аккаунт для неё
		// знает клиент — если, конечно, сюда пришёл он, а не стаб из теста.
		uid := func() string { return "" }
		if u, ok := c.(interface{ UserID() string }); ok {
			uid = u.UserID
		}
		n = logNotifier{log, uid}
	}
	if store == nil {
		store = NewMemorySeenStore()
	}
	return &Watcher{
		client:   c,
		log:      log,
		notifier: n,
		store:    store,
		types:    types,
		interval: interval,
		now:      time.Now,
	}
}

// Publish подключает снимок лобби, из которого читают страницы.
func (w *Watcher) Publish(l *LobbySnapshot) { w.lobby = l }

// Langs подключает выбор языковых разделов — тот же, что у клиента.
func (w *Watcher) Langs(f func(context.Context) []string) { w.langs = f }

// LobbySwitch — рубильник опроса лобби. В бою это настройки в базе.
type LobbySwitch interface {
	LobbyWatchEnabled(ctx context.Context) (bool, error)
}

// Gate подключает рубильник: выключенный воркер в лобби не ходит, но
// проверяет рубильник каждый тик и включается без перезапуска.
func (w *Watcher) Gate(s LobbySwitch) { w.gate = s }

// enabled спрашивает рубильник и пишет в лог только смену состояния.
// Не прочитался — считаем включённым: лучше лишний опрос, чем молча
// вставший поиск.
func (w *Watcher) enabled(ctx context.Context) bool {
	if w.gate == nil {
		return true
	}
	on, err := w.gate.LobbyWatchEnabled(ctx)
	if err != nil {
		w.log.Error("рубильник лобби", "err", err)
		on = true
	}
	if on == w.paused {
		if on {
			w.log.Info("поиск новых партий включён")
		} else {
			w.log.Info("поиск новых партий выключен рутом")
		}
	}
	w.paused = !on
	return on
}

// Feed подключает очередь на разбор. Лобби воркер и так опрашивает раз
// в минуту — второй такой опрос заводить незачем.
func (w *Watcher) Feed(q gameQueue) { w.queue = q }

// Run крутится до отмены контекста. Первый проход делает сразу, не дожидаясь
// первого тика.
func (w *Watcher) Run(ctx context.Context) {
	w.log.Info("следим за лобби Supremacy", "interval", w.interval)

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		if !w.enabled(ctx) {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			continue
		}
		err := w.poll(ctx)
		// Причину отказа видит и рут на странице поиска карт, не только лог.
		if w.lobby != nil && ctx.Err() == nil {
			w.lobby.fail(err)
		}
		switch {
		case ctx.Err() != nil:
			// Опрос оборвала остановка приложения — жаловаться не на что.
			return
		case err != nil:
			w.noteFailure(err)
		default:
			w.noteSuccess()
		}
		w.heartbeat(w.now())

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// noteFailure печатает отказ, прореживая повторы одного и того же.
func (w *Watcher) noteFailure(err error) {
	w.stats.fails++

	if msg := err.Error(); msg != w.lastFail {
		w.failures = 1
		w.lastFail = msg
		w.log.Error("опрос лобби", "err", err)
		return
	}
	w.failures++
	if w.failures%errorRepeatEvery == 0 {
		w.log.Error("опрос лобби не удаётся", "err", err, "подряд", w.failures)
	}
}

// noteSuccess сообщает, что лобби снова отвечает. Без этой строки в логе
// видно начало сбоя, но не его конец.
func (w *Watcher) noteSuccess() {
	if w.failures == 0 {
		return
	}
	w.log.Info("опрос лобби восстановился", "неудач подряд", w.failures)
	w.failures = 0
	w.lastFail = ""
}

// heartbeat раз в heartbeatEvery подводит итог в Info. Первый вызов печатает
// сразу: подтверждение, что воркер поднялся и лобби отвечает, нужно на старте,
// а не через час.
func (w *Watcher) heartbeat(now time.Time) {
	if !w.lastBeat.IsZero() && now.Sub(w.lastBeat) < heartbeatEvery {
		return
	}
	w.log.Info("воркер лобби жив",
		"опросов", w.stats.polls,
		"неудач", w.stats.fails,
		"новых", w.stats.reported,
		"лобби", w.stats.games,
		"ждём вестей", w.stats.matched,
	)
	w.lastBeat = now
	w.stats = pollStats{}
}

func (w *Watcher) poll(ctx context.Context) error {
	var langs []string
	if w.langs != nil {
		langs = w.langs(ctx)
	}
	if w.known == nil {
		// Первый опрос после запуска: разделы прежние, а их партии помнит
		// хранилище — молчать не о чем.
		w.known = make(map[string]bool)
		for _, l := range langs {
			w.known[l] = true
		}
	}

	games, err := w.client.OpenGames(ctx)
	// Один раздел не ответил — остальные разбираем как обычно, а об отказе
	// говорим в конце.
	var partial *LobbyPartial
	if err != nil && !errors.As(err, &partial) {
		return err
	}

	now := w.now()

	// Очередь берёт всё лобби, а не только подходящее под счётчики
	// уведомлений: они — про то, о чём сообщать человеку, а архив коалиций
	// собирает про всех. Уже известные партии очередь пропустит сама.
	if w.queue != nil {
		w.queue.Enqueue(ctx, games)
	}

	playable := make([]Game, 0, len(games))
	ids := make([]string, 0, len(games))
	for _, g := range games {
		if !skipped(g.Title) {
			playable = append(playable, g)
			ids = append(ids, g.GameID)
		}
	}
	if w.lobby != nil {
		w.lobby.set(playable, now)
	}

	types, err := w.syncTypes(ctx, playable, now)
	if err != nil {
		return fmt.Errorf("типы карт: %w", err)
	}
	seen, err := w.store.Seen(ctx, ids)
	if err != nil {
		return fmt.Errorf("проверка кеша игр: %w", err)
	}

	// Запоминаем и те игры, о которых молчим: поставленный позже счётчик
	// касается только партий, появившихся после него.
	quiet := make(map[string]string, len(playable))
	var reported, awaited int
	for _, g := range playable {
		t := types[g.MapType()]
		if t.Remaining > 0 {
			awaited++
		}
		fresh := w.langs == nil || w.known[g.lobby]
		if seen[g.GameID] || t.Remaining <= 0 || !fresh {
			quiet[g.GameID] = g.Title
			continue
		}
		if err := w.notifier.Notify(ctx, g); err != nil {
			// Ни в кеш не кладём, ни счётчик не трогаем: попробуем
			// сообщить на следующем тике.
			w.log.Error("уведомление", "gameID", g.GameID, "err", err)
			continue
		}
		reported++
		// Сразу, а не со всеми: оборвись опрос дальше, об этой игре
		// сообщили бы второй раз.
		if err := w.store.Mark(ctx, map[string]string{g.GameID: g.Title}, now); err != nil {
			w.log.Error("запись в кеш игр", "gameID", g.GameID, "err", err)
		}
		left, err := w.types.Spend(ctx, t.ID)
		if err != nil {
			w.log.Error("счётчик уведомлений", "тип", t.Title, "err", err)
			left = t.Remaining - 1
		}
		t.Remaining = left
		types[g.MapType()] = t
	}
	if err := w.store.Mark(ctx, quiet, now); err != nil {
		return fmt.Errorf("запись в кеш игр: %w", err)
	}

	// Запомнены только ответившие разделы; убранный из настроек забывается,
	// и вернувшись, снова начнёт молча.
	known := make(map[string]bool, len(langs))
	for _, l := range langs {
		known[l] = w.known[l] || partial == nil || partial.Failed[l] == nil
	}
	w.known = known

	// Чистка после отметок, а не до: игра, что ещё висит в лобби, свою
	// запись только что освежила. Не вышла — попробуем в следующий раз.
	if n, err := w.store.Forget(ctx, now.Add(-seenRetention)); err != nil {
		w.log.Error("чистка кеша игр", "err", err)
	} else if n > 0 {
		w.log.Debug("из кеша игр убраны старые записи", "count", n)
	}

	w.stats.polls++
	w.stats.reported += reported
	w.stats.games = len(games)
	w.stats.matched = awaited

	w.log.Debug("лобби опрошено",
		"всего", len(games), "ждём вестей", awaited, "новых", reported)
	if partial != nil {
		return partial
	}
	return nil
}

// syncTypes записывает встреченные типы карт и возвращает их счётчики.
func (w *Watcher) syncTypes(ctx context.Context, games []Game, at time.Time) (map[domain.MapTypeKey]domain.MapType, error) {
	out := make(map[domain.MapTypeKey]domain.MapType)
	var met []domain.MapType
	for _, g := range games {
		key := g.MapType()
		if _, ok := out[key]; ok {
			continue
		}
		t := domain.MapType{MapTypeKey: key, ScenarioID: g.ScenarioID}
		out[key] = t
		met = append(met, t)
	}
	stored, err := w.types.Sync(ctx, met, at)
	if err != nil {
		return nil, err
	}
	for _, t := range stored {
		out[t.MapTypeKey] = t
	}
	return out, nil
}

// skipped — обучающая ли это партия. «[Tutorial] - The Great War» висит
// в лобби всегда, и сообщать о ней не о чем.
func skipped(title string) bool {
	lower := strings.ToLower(title)
	for _, skip := range skipTitles {
		if strings.Contains(lower, skip) {
			return true
		}
	}
	return false
}

type logNotifier struct {
	log    *slog.Logger
	userID func() string
}

func (n logNotifier) Notify(_ context.Context, g Game) error {
	n.log.Info("найдена игра",
		"title", g.Title,
		"gameID", g.GameID,
		"свободно", g.OpenSlots,
		"игроков", g.NrOfPlayers,
		"день", g.DayOfGame,
		"url", PlayURL(n.userID()),
	)
	return nil
}
