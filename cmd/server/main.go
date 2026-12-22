package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"Vendetta_admin/internal/auth"
	"Vendetta_admin/internal/config"
	"Vendetta_admin/internal/domain"
	"Vendetta_admin/internal/repo"
	"Vendetta_admin/internal/storage"
	"Vendetta_admin/internal/supremacy"
	"Vendetta_admin/internal/web"
)

func main() {
	// Уровень задаётся конфигом, а логгер нужен раньше, чем конфиг прочитан
	// (иначе ошибку чтения некуда написать). LevelVar разрешает это
	// противоречие: он подкручивается уже после старта.
	level := new(slog.LevelVar)
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	if err := run(log, level); err != nil {
		log.Error("остановка с ошибкой", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger, level *slog.LevelVar) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	level.Set(cfg.LogLevel)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := storage.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	users := repo.NewUsers(pool)
	sessions := repo.NewSessions(pool)
	audit := repo.NewAudit(pool)
	logins := repo.NewLogins(pool)
	players := repo.NewPlayers(pool)
	clans := repo.NewClans(pool)
	traits := repo.NewTraits(pool)
	enemies := repo.NewEnemies(pool)
	friends := repo.NewFriends(pool)
	tasks := repo.NewGameTasks(pool)
	buildQueue := repo.NewBuildQueue(pool)
	heroPlans := repo.NewHeroPlans(pool)
	marketOrders := repo.NewMarketOrders(pool)
	alliances := repo.NewAlliances(pool)
	gamePlayers := repo.NewGamePlayers(pool)
	coalitions := repo.NewCoalitions(pool)
	settings := repo.NewSettings(pool)
	heroes := repo.NewHeroes(pool)
	checked := repo.NewCheckedGames(pool)
	mapChecks := repo.NewMapChecks(pool)
	topAlliances := repo.NewTopAlliances(pool)
	userStats := repo.NewUserStats(pool)
	feedback := repo.NewFeedback(pool)
	hunts := repo.NewHunts(pool)
	mapTypes := repo.NewMapTypes(pool)
	// Снимок лобби наполняет воркер, а читают страницы.
	lobby, huntLobby := &supremacy.LobbySnapshot{}, &supremacy.LobbySnapshot{}
	provinceRepo := repo.NewProvinces(pool)

	if err := seedRoot(ctx, log, users, cfg); err != nil {
		return err
	}

	// Список карт есть сразу, не дожидаясь опроса лобби и даже без
	// игрового аккаунта.
	if err := mapTypes.Seed(ctx, domain.CatalogTypes()); err != nil {
		return fmt.Errorf("справочник карт: %w", err)
	}

	// Языковые разделы лобби выбирает рут; пока не выбрал — тот, что в .env.
	// У поиска игр и у поиска игроков выбор свой.
	langsOf := func(key string) func(context.Context) []string {
		return func(ctx context.Context) []string {
			langs, err := settings.Langs(ctx, key)
			if err != nil {
				log.Error("языки лобби", "err", err)
			}
			if len(langs) == 0 {
				return []string{cfg.S1914Lang}
			}
			return langs
		}
	}
	lobbyLangs := langsOf(repo.SettingLobbyLangs)

	// Клиент игры нужен и воркеру лобби, и рутовому разделу «Игры»,
	// поэтому он один на приложение. Без S1914_USER остаётся пустым —
	// раздел это переживает и сам объясняет, чего не хватает.
	var s1914 *supremacy.Client
	if cfg.S1914User != "" {
		s1914 = supremacy.NewClient(cfg.S1914User, cfg.S1914Password, cfg.S1914Lang, log)
		// Подпись переживает перезапуск: сайт игры считает частые входы
		// подозрительными и отвечает отказом всем сразу, а живая подпись
		// делает вход при старте ненужным.
		s1914.UseSessionStore(s1914Sessions{settings})
		s1914.UseLobbyLangs(lobbyLangs)
	}

	authSvc := auth.NewService(users, sessions, logins, log, cfg.SessionTTL, cfg.CookieSecure)
	deps := web.Deps{
		Log: log, Auth: authSvc, Users: users, Sessions: sessions,
		Audit: audit, Logins: logins, Players: players, Clans: clans, Traits: traits,
		Enemies: enemies, Friends: friends, Feedback: feedback, Alliances: alliances, GamePlayers: gamePlayers,
		Tasks: tasks, HeroEvery: cfg.S1914HeroEvery, HeroEveryMax: cfg.S1914HeroEveryMax,
		BuildQueue: buildQueue, HeroPlans: heroPlans, Market: marketOrders,
		Coalitions: coalitions, Settings: settings, Heroes: heroes,
		Checked: checked, Checks: mapChecks,
		TopAlliances: topAlliances, UserStats: userStats, Hunts: hunts,
		Health: pool.Ping, CookieSecure: cfg.CookieSecure,
		TrustedProxies: cfg.TrustedProxies, Overview: repo.NewOverview(pool),
		Snapshots: repo.NewClientSnapshots(pool), Provinces: provinceRepo,
		MapTypes: mapTypes, Lobby: lobby, HuntLobby: huntLobby, LobbyLang: cfg.S1914Lang,
	}
	// Чат из «Настроек» главнее того, что в .env.
	var tg *supremacy.TelegramNotifier
	if cfg.TelegramToken != "" {
		tg = supremacy.NewTelegramNotifier(cfg.TelegramToken,
			func(ctx context.Context) (domain.TelegramChat, error) {
				chat, err := settings.TelegramChat(ctx)
				if err != nil || chat.ID != "" {
					return chat, err
				}
				return domain.TelegramChat{ID: cfg.TelegramChatID, Topic: cfg.TelegramTopicID}, nil
			},
			func() string {
				if s1914 == nil {
					return ""
				}
				return s1914.UserID()
			})
		deps.Telegram = tg
	}
	// Присваиваем только настроенного клиента: типизированный nil в интерфейсе
	// на проверку `== nil` не отвечает, и раздел счёл бы аккаунт настроенным.
	if s1914 != nil {
		deps.Games = s1914
		deps.Nicks = s1914
	}

	srv, err := web.NewServer(deps)
	if err != nil {
		return err
	}

	go cleanupHourly(ctx, log, "протухшие сессии", sessions.DeleteExpired)
	// Журналы входов и действий из интерфейса не чистятся вовсе — кнопка
	// «очистить» сделала бы их бесполезными: первым делом почистили бы
	// ровно то, из-за чего в журнал пришли. Записи уходят только по сроку.
	go cleanupHourly(ctx, log, "давние записи о входах", func(ctx context.Context) (int64, error) {
		return logins.Forget(ctx, time.Now().Add(-domain.LoginLogTTL))
	})
	go cleanupHourly(ctx, log, "давние записи журнала", func(ctx context.Context) (int64, error) {
		return audit.Forget(ctx, time.Now().Add(-domain.AuditLogTTL))
	})
	// Страница проверенных партий и без этого показывает только свежее —
	// уборка нужна затем, чтобы таблица не росла вечно.
	go cleanupHourly(ctx, log, "давние проверки партий", func(ctx context.Context) (int64, error) {
		return checked.Forget(ctx, time.Now().Add(-domain.CheckedGamesTTL))
	})
	go cleanupHourly(ctx, log, "типы карт, ушедшие из лобби", func(ctx context.Context) (int64, error) {
		return mapTypes.Forget(ctx, time.Now().Add(-domain.MapTypeTTL))
	})
	// Счёту открытий карты хватило бы и сегодняшнего дня, но по этим же
	// строкам рут смотрит, сколько карт открывают в день, поэтому храним
	// их, пока это интересно.
	go cleanupHourly(ctx, log, "счёт открытий карты", func(ctx context.Context) (int64, error) {
		return mapChecks.Forget(ctx, repo.Day(time.Now().Add(-domain.MapChecksTTL)))
	})

	if s1914 != nil {
		seen := repo.NewSupremacyGames(pool)

		// Нулевой notifier воркер понимает как «пиши в лог» — именно это и
		// нужно, когда телеграм не настроен.
		var notifier supremacy.Notifier
		// Поиск игроков пишет в тот же чат, что и о найденных играх. Без
		// телеграма — только в лог; типизированный nil в интерфейс не кладём.
		var huntNotifier supremacy.HuntNotifier
		if tg != nil {
			notifier, huntNotifier = tg, tg
			log.Info("о найденных играх пишем в телеграм")
		} else {
			log.Warn("телеграм не настроен, о найденных играх будет только запись в логе")
		}

		watcher := supremacy.NewWatcher(s1914, cfg.S1914PollEvery, log, notifier, seen, mapTypes)
		watcher.Publish(lobby)
		watcher.Langs(lobbyLangs)
		// Рубильник рута в «Настройках»: выключенный воркер в лобби не ходит.
		watcher.Gate(settings)

		// Архив коалиций кормится тем же опросом лобби: заводить второй
		// незачем. Счётчики уведомлений его не касаются — они про то,
		// о чём сообщать человеку, а собираем мы про все партии.
		scanner := supremacy.NewCoalitionScanner(s1914, coalitions, settings, cfg.S1914CoalitionEvery, log)
		// Врагов из личных списков обход отмечает попутно — в партиях,
		// куда и так зашёл.
		scanner.WatchEnemies(hunts)
		// И провинции каждого захода — сырьё для поиска мультиаккаунтов.
		scanner.KeepProvinces(provinceRepo)
		watcher.Feed(scanner)

		// Воркеры расходятся по очереди, а не стартуют все разом: ходят они
		// в игру под одной подписью, и пятью запросами в одну секунду
		// начинать разговор с сайтом ни к чему. Смещение остаётся с ними
		// навсегда — тикер каждого отсчитывает от своего старта, поэтому
		// и дальше они не сходятся в одну секунду.
		//
		// Порядок по нужности: лобби ищет новые партии, и ждать ему обиднее
		// всех; топ кланов обновляется раз в шесть часов и подождёт минуту
		// без всякого ущерба.
		startAfter(ctx, 0, watcher.Run)
		startAfter(ctx, workerStagger, scanner.Run)

		// Автопилот ходит только в те партии, где кнопку включили руками,
		// поэтому запускается всегда: без включённых партий он молчит.
		autopilot := supremacy.NewAutopilot(s1914, tasks, cfg.S1914HeroEvery, cfg.S1914HeroEveryMax, log)
		startAfter(ctx, 2*workerStagger, autopilot.Run)

		// Очередь строительства ходит не по расписанию, а к событию:
		// партия сама говорит, когда в ней освободится слот или накопятся
		// ресурсы. Без очередей воркер только просыпается раз в минуту
		// и смотрит в свою базу.
		builder := supremacy.NewBuilder(s1914, buildQueue, log)
		startAfter(ctx, 5*workerStagger, builder.Run)

		// Отложенное размещение героев: как и очередь, ходит к сроку —
		// к началу нужного дня партии, — а до него спрашивает только базу.
		heroPlanner := supremacy.NewHeroPlanner(s1914, heroPlans, log)
		startAfter(ctx, 7*workerStagger, heroPlanner.Run)

		// Заявки на покупку с биржи: в партию — раз в несколько минут,
		// свой срок у каждой заявки; без заявок — только база.
		market := supremacy.NewMarketWatcher(s1914, marketOrders, log)
		startAfter(ctx, 8*workerStagger, market.Run)

		// Кланы игроков спрашивает воркер, а не страница карты: сайт игры
		// отвечает про одного игрока за раз. Очередь ему наполняют сами
		// открытые партии, поэтому без них он молчит.
		alliancesWatcher := supremacy.NewAllianceWatcher(s1914, alliances, players, cfg.S1914AllianceEvery, log)
		startAfter(ctx, 3*workerStagger, alliancesWatcher.Run)

		// Топ кланов, в отличие от них, ни от каких партий не зависит:
		// он спрашивает рейтинг игры и сам решает, не пора ли обновиться.
		top := supremacy.NewTopWatcher(s1914, topAlliances, cfg.S1914TopEvery, log)
		startAfter(ctx, 4*workerStagger, top.Run)

		// Поиск игроков смотрит составы открытых партий лобби. Пока искать
		// некого, в игру не ходит — только спрашивает свою базу.
		hunter := supremacy.NewHunter(s1914.WithLangs(langsOf(repo.SettingHuntLangs)), hunts, huntNotifier, cfg.S1914HuntEvery, log)
		hunter.Limit(mapTypes)
		hunter.Gate(settings)
		hunter.Publish(huntLobby)
		startAfter(ctx, 6*workerStagger, hunter.Run)
	}

	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// Полторы минуты — не запас «на всякий случай», а следствие: страница
		// большой партии ждёт сайт игры до минуты (bigGameTimeout), и рвать
		// её раньше значит показать человеку пустоту вместо карты. Свой срок
		// у каждой страницы свой, этот — только верхняя граница.
		WriteTimeout: 90 * time.Second,
		IdleTimeout:  2 * time.Minute,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("сервер запущен", "addr", cfg.ListenAddr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Info("получен сигнал, останавливаемся")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return httpSrv.Shutdown(shutdownCtx)
}

func seedRoot(ctx context.Context, log *slog.Logger, users *repo.Users, cfg *config.Config) error {
	hash, err := auth.HashPassword(cfg.RootPassword)
	if err != nil {
		return err
	}
	created, err := users.EnsureRoot(ctx, cfg.RootEmail, cfg.RootNickname, hash)
	if err != nil {
		return err
	}
	if created {
		log.Info("создан рут-пользователь", "nickname", cfg.RootNickname, "email", cfg.RootEmail)
	}
	return nil
}

// cleanupHourly раз в час зовёт уборку и пишет в лог, сколько убрано.
// Так таблицы, которые растут сами — сессии, журналы, счётчики, — не
// растут вечно. Ошибка уборки ничего не роняет: через час будет новая.
func cleanupHourly(ctx context.Context, log *slog.Logger, what string, forget func(context.Context) (int64, error)) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n, err := forget(ctx)
			if err != nil {
				log.Error("уборка: "+what, "err", err)
				continue
			}
			if n > 0 {
				log.Info("уборка: "+what, "count", n)
			}
		}
	}
}

// s1914Sessions — переходник между настройками в базе и клиентом игры.
// У каждого своя структура подписи: repo не должен знать про Supremacy,
// а клиент игры — про базу.
type s1914Sessions struct{ settings *repo.Settings }

func (s s1914Sessions) LoadSession(ctx context.Context) (supremacy.SavedSession, bool, error) {
	saved, ok, err := s.settings.LoadSession(ctx)
	if err != nil || !ok {
		return supremacy.SavedSession{}, false, err
	}
	return supremacy.SavedSession{
		UserID: saved.UserID, AuthHash: saved.AuthHash,
		AuthTstamp: saved.AuthTstamp, SavedAt: saved.SavedAt,
	}, true, nil
}

func (s s1914Sessions) SaveSession(ctx context.Context, sess supremacy.SavedSession) error {
	return s.settings.SaveSession(ctx, repo.SavedSession{
		UserID: sess.UserID, AuthHash: sess.AuthHash,
		AuthTstamp: sess.AuthTstamp, SavedAt: sess.SavedAt,
	})
}

// workerStagger — шаг, с которым воркеры расходятся на старте. Пятнадцать
// секунд: меньше — и они всё ещё толкаются, больше — и запуск заметно
// растягивается, а лобби с топом кланов должны разъехаться в пределах минуты.
const workerStagger = 15 * time.Second

// startAfter запускает воркер, выждав своё. Остановка приложения отменяет
// и ожидание: воркеру, который ещё не начал, начинать уже незачем.
func startAfter(ctx context.Context, wait time.Duration, run func(context.Context)) {
	go func() {
		if wait > 0 {
			timer := time.NewTimer(wait)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
		}
		run(ctx)
	}()
}
