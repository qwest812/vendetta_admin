package web

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"Vendetta_admin/internal/auth"
	"Vendetta_admin/internal/domain"
	"Vendetta_admin/internal/repo"
	"Vendetta_admin/internal/supremacy"
)

type Server struct {
	log      *slog.Logger
	auth     *auth.Service
	users    *repo.Users
	sessions *repo.Sessions
	audit    *repo.Audit
	// logins — журнал входов: кто, откуда и получилось ли. Смотрит его
	// рут, а число подсетей видно в «Доступах».
	logins  *repo.Logins
	players *repo.Players
	clans   *repo.Clans
	traits  *repo.Traits
	// Личные списки: устроены одинаково, различаются таблицей и словами.
	enemies *relationSection
	friends *relationSection
	games   gameSource
	// nicks — откуда регистрация берёт ник по игровому ID; signups —
	// счёт её попыток по подсетям; logins — счёт неудачных входов.
	nicks       nickSource
	signups     *attemptLimiter
	loginLimits *loginLimiter
	// feedback — обращения в админку и переписка по ним.
	feedback *repo.Feedback
	// alliances — кеш кланов Supremacy: сайт игры отвечает про одного
	// игрока за раз, а карту красят все сразу.
	alliances *repo.Alliances
	// topAlliances — снимок верхушки рейтинга кланов игры. Отдельно
	// от alliances: там клан игрока, здесь место клана в рейтинге.
	topAlliances *repo.TopAlliances
	// userStats — боевой счёт игроков с сайта игры: уровень и кд. По ним
	// карта сравнивает участников партии со смотрящим.
	userStats *repo.UserStats
	hunts     *repo.Hunts
	// gamePlayers — что игра рассказала про игроков при заходе в партию:
	// ник и бан. Пишется на каждом заходе, читается в карточке игрока.
	gamePlayers *repo.GamePlayers
	// coalitions — архив «кто с кем союзничал»: очередь обхода и то,
	// что в ней нашлось. settings — общие переключатели, из них раздел
	// берёт один: включён ли обход.
	coalitions *repo.Coalitions
	settings   *repo.Settings
	// heroes — справочник героев игры: снимок и портреты. Пусто в базе
	// означает «живём вшитым в образ», см. heroSnapshot.
	heroes *repo.Heroes
	tasks  *repo.GameTasks
	// builds — очередь строительства: страница партии её показывает и правит,
	// а ставит здания воркер.
	builds *repo.BuildQueue
	// heroPlans — отложенные размещения героев, см. supremacy.HeroPlanner.
	heroPlans *repo.HeroPlans
	// market — заявки на покупку с биржи, см. supremacy.MarketWatcher.
	market *repo.MarketOrders
	// heroEveryMax — верхняя граница той же паузы: она случайна, и на
	// странице партии написан диапазон, а не одно число.
	heroEveryMax time.Duration
	// heroEvery — нижняя граница паузы воркера с кнопкой Мейв; показывается на
	// странице партии, чтобы обещание в интерфейсе не расходилось с делом.
	heroEvery time.Duration
	// checks — дневной счёт проверок карты: сколько их у кого осталось.
	checks *repo.MapChecks
	// checked — личные списки проверенных партий: у каждого свой.
	checked *repo.CheckedGames
	// mapTickets — кому какую карту только что показали: по ним запрос
	// состава дорисовывает карту, не беря проверку второй раз.
	mapTickets *mapTickets
	health     func(context.Context) error
	// cookieSecure — тот же флаг, что у куки сессии: язык хранится в куке,
	// и жить она должна по тем же правилам.
	cookieSecure   bool
	trustedProxies []netip.Prefix
	overviewRepo   *repo.Overview
	snapshots      *repo.ClientSnapshots
	provinces      *repo.Provinces
	// mapTypes — типы карт со счётчиками уведомлений, lobby — открытые
	// партии по последнему опросу воркера.
	mapTypes *repo.MapTypes
	lobby    *supremacy.LobbySnapshot
	// huntLobby — то же, но глазами поиска игроков: языки у него свои.
	huntLobby *supremacy.LobbySnapshot
	// lobbyLang — раздел лобби из .env: действует, пока рут не выбрал сам.
	lobbyLang string
	// telegram — бот для уведомлений; nil — токен не задан.
	telegram telegramBot
	pages    site
}

type Deps struct {
	Log      *slog.Logger
	Auth     *auth.Service
	Users    *repo.Users
	Sessions *repo.Sessions
	Audit    *repo.Audit
	// Logins — журнал входов. Пишет его auth, читает рутовая страница.
	Logins  *repo.Logins
	Players *repo.Players
	Clans   *repo.Clans
	Traits  *repo.Traits
	Enemies *repo.Relations
	Friends *repo.Relations
	// Feedback — обратная связь: обращения пользователей и ответы на них.
	Feedback *repo.Feedback
	// Games — аккаунт Supremacy 1914 для рутового раздела «Игры».
	// Пусто, если аккаунт не настроен: раздел тогда скажет об этом сам.
	Games gameSource
	// Nicks — сайт игры для регистрации: ник по игровому ID. Пусто, если
	// аккаунт не настроен, — регистрация тогда скажет, что недоступна.
	Nicks nickSource
	// Alliances — кеш кланов из самой Supremacy, по ним красится карта партии.
	Alliances *repo.Alliances
	// TopAlliances — верхушка рейтинга кланов: по ней карта отмечает,
	// кто в партии играет за топовый клан.
	TopAlliances *repo.TopAlliances
	// GamePlayers — ники и баны игроков, увиденные при заходах в партии.
	GamePlayers *repo.GamePlayers
	// UserStats — боевой счёт игроков: уровень и кд для сравнения на карте.
	UserStats *repo.UserStats
	// Hunts — поиск игроков в лобби: кого ищем и где нашли. Только руту.
	Hunts *repo.Hunts
	// Tasks — что админка делает в партиях сама, HeroEvery и HeroEveryMax —
	// границы случайной паузы между заходами.
	Tasks        *repo.GameTasks
	HeroEvery    time.Duration
	HeroEveryMax time.Duration
	// BuildQueue — очередь строительства партий: её ведёт рут на странице
	// партии, а ставит здания воркер.
	BuildQueue *repo.BuildQueue
	HeroPlans  *repo.HeroPlans
	Market     *repo.MarketOrders
	// Coalitions — архив коалиций, Settings — общие переключатели админки.
	Coalitions *repo.Coalitions
	Settings   *repo.Settings
	// Heroes — справочник героев Supremacy, каким его обновляет рут.
	Heroes *repo.Heroes
	// Checked — какие партии кто смотрел: список у каждого свой.
	Checked *repo.CheckedGames
	// Checks — дневной счёт проверок карты.
	Checks *repo.MapChecks
	// Overview — запросы «Обзора»: место игрока в базе, союзники, альянс.
	Overview *repo.Overview
	// Snapshots — снимки партий из расширения: «Ваши партии» в «Обзоре».
	Snapshots *repo.ClientSnapshots
	// Provinces — провинции по заходам сбора коалиций: второй источник
	// «Ваших партий», без расширения.
	Provinces *repo.Provinces
	// MapTypes — типы карт и сколько уведомлений о каждом осталось.
	MapTypes *repo.MapTypes
	// Telegram — бот для уведомлений. Пусто — токен не задан.
	Telegram telegramBot
	// Lobby — открытые партии по последнему опросу воркера.
	Lobby *supremacy.LobbySnapshot
	// HuntLobby — лобби глазами поиска игроков.
	HuntLobby *supremacy.LobbySnapshot
	// LobbyLang — языковой раздел лобби по умолчанию.
	LobbyLang string
	// Health проверяет живость зависимостей для /healthz.
	Health func(context.Context) error
	// CookieSecure — ставить ли кукам флаг Secure. Тот же, что у сессии.
	CookieSecure bool
	// TrustedProxies — от кого принимать X-Real-IP, см. realIP.
	TrustedProxies []netip.Prefix
}

func NewServer(d Deps) (*Server, error) {
	tmpls, err := parseSite()
	if err != nil {
		return nil, err
	}
	s := &Server{
		log: d.Log, auth: d.Auth, users: d.Users, sessions: d.Sessions,
		audit: d.Audit, logins: d.Logins,
		players: d.Players, clans: d.Clans, traits: d.Traits,
		feedback: d.Feedback,
		games:    d.Games, alliances: d.Alliances, topAlliances: d.TopAlliances,
		nicks: d.Nicks, signups: newSignupLimiter(), loginLimits: newLoginLimiter(),
		gamePlayers: d.GamePlayers, userStats: d.UserStats, hunts: d.Hunts,
		coalitions: d.Coalitions, settings: d.Settings, heroes: d.Heroes,
		checked: d.Checked, checks: d.Checks, mapTickets: newMapTickets(),
		tasks: d.Tasks, heroEvery: d.HeroEvery, heroEveryMax: d.HeroEveryMax,
		builds: d.BuildQueue, heroPlans: d.HeroPlans, market: d.Market,
		health: d.Health, cookieSecure: d.CookieSecure, pages: tmpls,
		trustedProxies: d.TrustedProxies, overviewRepo: d.Overview, snapshots: d.Snapshots,
		provinces: d.Provinces, mapTypes: d.MapTypes, lobby: d.Lobby, huntLobby: d.HuntLobby, lobbyLang: d.LobbyLang, telegram: d.Telegram,
	}
	s.enemies = newRelationSection(s, d.Enemies, enemyWords)
	s.friends = newRelationSection(s, d.Friends, friendWords)
	return s, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))

	// Публичное: проверка живости, вход, регистрация и выбор языка. Язык
	// публичен намеренно: переключатель нужен и на странице входа.
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /lang/{lang}", s.setLang)
	mux.HandleFunc("GET /login", s.loginForm)
	mux.Handle("POST /login", http.HandlerFunc(s.loginSubmit))
	// Регистрация пускает сразу, с самыми узкими правами: обычная роль,
	// базовый пакет. Раздел «Игры» открыт сразу — карта партии и есть то,
	// ради чего регистрируются; проверок в сутки столько, сколько по
	// умолчанию. Остальное выдаёт рут, как раньше.
	// Политика конфиденциальности расширения: её ссылку требует магазин
	// Chrome, и открываться она должна без входа.
	mux.HandleFunc("GET /privacy", s.privacy)
	mux.HandleFunc("GET /register", s.registerForm)
	mux.Handle("POST /register", http.HandlerFunc(s.registerSubmit))
	mux.Handle("POST /logout", auth.VerifyCSRF(http.HandlerFunc(s.logout)))

	// Поиск и просмотр — всем авторизованным.
	user := auth.RequireRole(domain.RoleUser)
	// Корень один на двоих: вошедшему — «Обзор», гостю — витрина. Отдельной
	// проверки роли тут нет, её делает index сам. Поиск живёт в «Игроках».
	mux.HandleFunc("GET /{$}", s.index)
	mux.Handle("GET /players", user(http.HandlerFunc(s.home)))
	// Мини-карта своей партии по снимку из расширения — для «Обзора».
	mux.Handle("GET /overview/map/{id}", user(http.HandlerFunc(s.miniMap)))
	// Мини-карта партии в карточке игрока — по доступу к «Играм», как
	// и всё, что показывает партии.
	mux.Handle("GET /players/{id}/map/{game}", user(auth.RequireGamesAccess(http.HandlerFunc(s.playerMiniMap))))
	mux.Handle("GET /search", user(http.HandlerFunc(s.search)))
	mux.Handle("GET /players/{id}", user(http.HandlerFunc(s.playerCard)))
	// Кланы смотрят все: это такой же справочник, как карточки игроков.
	// Статусы правит админ — они политика, а не наблюдение.
	mux.Handle("GET /clans", user(http.HandlerFunc(s.clansList)))
	mux.Handle("GET /clans/{id}", user(http.HandlerFunc(s.clanCard)))
	mux.Handle("GET /faq", user(http.HandlerFunc(s.faq)))
	// Портреты героев: часть из них лежит в базе, часть вшита в образ,
	// поэтому отдаёт их обработчик, а не файловый сервер статики.
	mux.Handle("GET /heroes/img/{name}", user(http.HandlerFunc(s.heroImage)))

	// Свой профиль ведёт каждый сам: имя, город и игровой ник — это справка
	// для своих. Чужой профиль отсюда не правится, пользователь берётся
	// из сессии.
	mux.Handle("GET /profile", user(http.HandlerFunc(s.profileForm)))
	mux.Handle("POST /profile", user(auth.VerifyCSRF(http.HandlerFunc(s.profileSave))))
	// Отключить расширение Chrome на всех устройствах разом, не выходя
	// из браузера, в котором это нажали.
	mux.Handle("POST /profile/extension/disconnect", user(auth.VerifyCSRF(http.HandlerFunc(s.profileExtensionDisconnect))))

	// Личные списки — враги и друзья — ведёт каждый сам: и обычный
	// пользователь тоже, поэтому права те же, что у заметок. Чужой список
	// не показывается и не правится — пользователь берётся из сессии,
	// а не из адреса. Разделы устроены одинаково, поэтому и роуты общие.
	//
	// Всё ручное закрывается рубильником в «Настройках»: manual оборачивает
	// обработчик внутри проверки роли, так что гость по-прежнему уходит
	// на вход, а не видит 404.
	manual := func(h http.HandlerFunc) http.Handler { return s.requireManual(h) }
	manualCSRF := func(h http.HandlerFunc) http.Handler { return s.requireManual(auth.VerifyCSRF(h)) }
	for _, sec := range []*relationSection{s.enemies, s.friends} {
		path := "/" + sec.words.Path
		mux.Handle("GET "+path, user(manual(sec.list)))
		mux.Handle("GET "+path+"/search", user(manual(sec.search)))
		mux.Handle("POST "+path, user(manualCSRF(sec.add)))
		mux.Handle("POST "+path+"/{playerID}", user(manualCSRF(sec.update)))
		// Пометка в строке поиска сама ничего не записывает: сперва
		// раскрывается форма заметки, и запись делает только её отправка.
		mux.Handle("GET "+path+"/{playerID}/mark", user(manual(sec.markBack)))
		mux.Handle("GET "+path+"/{playerID}/mark/form", user(manual(sec.markForm)))
		mux.Handle("POST "+path+"/{playerID}/mark", user(manualCSRF(sec.mark)))
		mux.Handle("POST "+path+"/{playerID}/delete", user(manualCSRF(sec.remove)))
	}

	// Обратная связь: писать может каждый, кому выдан доступ. Своё обращение
	// видит автор, все — админ; отвечают обе стороны, а закрывает админ или
	// сам автор. Кто есть кто, решает обработчик: пользователь берётся
	// из сессии, а не из адреса.
	mux.Handle("GET /feedback", user(http.HandlerFunc(s.feedbackList)))
	mux.Handle("POST /feedback", user(auth.VerifyCSRF(http.HandlerFunc(s.feedbackCreate))))
	mux.Handle("GET /feedback/{id}", user(http.HandlerFunc(s.feedbackTicket)))
	mux.Handle("POST /feedback/{id}/reply", user(auth.VerifyCSRF(http.HandlerFunc(s.feedbackReply))))
	mux.Handle("POST /feedback/{id}/close", user(auth.VerifyCSRF(http.HandlerFunc(s.feedbackClose))))

	// Признаки и комментарии оставляют все авторизованные: замечает
	// поведение тот, кто играет рядом, а не тот, у кого есть право править
	// карточку. Отметки идут в журнал так же, как правки карточки, и обе
	// формы личные — правят они только своё.
	//
	// Удаление комментария разрешает сам хендлер: свой убирает автор, чужой
	// админ и выше. Снятие признака у всех разом — админское, это средство
	// против наговора.
	mux.Handle("POST /players/{id}/traits", user(manualCSRF(s.traitsSave)))
	mux.Handle("POST /players/{id}/heroes", user(manualCSRF(s.heroesSave)))
	mux.Handle("POST /players/{id}/comments", user(manualCSRF(s.commentSave)))
	mux.Handle("POST /comments/{commentID}/delete", user(manualCSRF(s.commentDelete)))

	// Управление доступами: админ и выше.
	admin := auth.RequireRole(domain.RoleAdmin)
	mux.Handle("GET /users", admin(http.HandlerFunc(s.usersList)))
	mux.Handle("POST /users", admin(auth.VerifyCSRF(http.HandlerFunc(s.usersCreate))))
	mux.Handle("POST /users/{id}/role", admin(auth.VerifyCSRF(http.HandlerFunc(s.usersSetRole))))
	mux.Handle("POST /users/{id}/active", admin(auth.VerifyCSRF(http.HandlerFunc(s.usersSetActive))))
	mux.Handle("POST /users/{id}/password", admin(auth.VerifyCSRF(http.HandlerFunc(s.usersResetPassword))))
	mux.Handle("GET /audit", admin(http.HandlerFunc(s.auditList)))

	// Карточки игроков — админ и выше.
	mux.Handle("GET /players/new", admin(manual(s.playerNew)))
	mux.Handle("POST /players", admin(manualCSRF(s.playerCreate)))
	mux.Handle("GET /players/{id}/edit", admin(manual(s.playerEdit)))
	mux.Handle("POST /players/{id}", admin(manualCSRF(s.playerUpdate)))

	mux.Handle("POST /players/{id}/traits/{traitID}/dropall", admin(manualCSRF(s.traitDropAll)))

	mux.Handle("POST /clans", admin(auth.VerifyCSRF(http.HandlerFunc(s.clanCreate))))
	mux.Handle("POST /clans/{id}", admin(auth.VerifyCSRF(http.HandlerFunc(s.clanUpdate))))
	mux.Handle("POST /clans/{id}/delete", admin(auth.VerifyCSRF(http.HandlerFunc(s.clanDelete))))

	root := auth.RequireRole(domain.RoleRoot)

	// Общие настройки — рутовые: справочник признаков один на всех, и его
	// правка меняет то, что видят остальные. Удаление признака снимает
	// отметки у всех игроков разом, и это тем более не админское дело.
	mux.Handle("GET /settings", root(http.HandlerFunc(s.settingsPage)))
	// Журнал входов — рутовый: по нему видно, откуда ходят все, и это
	// не то же самое, что журнал правок, открытый админу. Ничего он
	// не меняет, поэтому роут один и только на чтение.
	mux.Handle("GET /logins", root(http.HandlerFunc(s.loginsPage)))
	mux.Handle("GET /signups", root(http.HandlerFunc(s.signupsPage)))
	mux.Handle("POST /settings/coalitions", root(auth.VerifyCSRF(http.HandlerFunc(s.coalitionScanToggle))))
	mux.Handle("POST /settings/telegram", root(auth.VerifyCSRF(http.HandlerFunc(s.telegramSet))))
	mux.Handle("GET /settings/telegram/chats", root(http.HandlerFunc(s.telegramFind)))
	mux.Handle("POST /settings/lobby", root(auth.VerifyCSRF(s.workerSwitch(repo.SettingLobbyWatch, mapWorkersPage))))
	// Воркеры лобби: «Поиск игр» и «Поиск игрока», у каждой страницы свои
	// настройки. live — список, который страница перечитывает сама.
	mux.Handle("GET /workers/maps", root(http.HandlerFunc(s.workerMaps)))
	mux.Handle("GET /workers/maps/live", root(http.HandlerFunc(s.workerMapsLive)))
	mux.Handle("POST /workers/maps/langs", root(auth.VerifyCSRF(s.workerLangs(repo.SettingLobbyLangs, mapWorkersPage))))
	mux.Handle("POST /workers/maps", root(auth.VerifyCSRF(http.HandlerFunc(s.workerMapAdd))))
	mux.Handle("POST /workers/maps/{id}/delete", root(auth.VerifyCSRF(http.HandlerFunc(s.workerMapDelete))))
	mux.Handle("GET /workers/players", root(http.HandlerFunc(s.workerPlayers)))
	mux.Handle("GET /workers/players/live", root(http.HandlerFunc(s.workerPlayersLive)))
	mux.Handle("GET /workers/players/hints", root(http.HandlerFunc(s.workerPlayerHints)))
	mux.Handle("POST /workers/players/langs", root(auth.VerifyCSRF(s.workerLangs(repo.SettingHuntLangs, playerWorkersPage))))
	mux.Handle("POST /workers/players/watch", root(auth.VerifyCSRF(s.workerSwitch(repo.SettingHuntWatch, playerWorkersPage))))
	mux.Handle("POST /workers/players", root(auth.VerifyCSRF(http.HandlerFunc(s.workerPlayerAdd))))
	mux.Handle("POST /workers/players/{id}/delete", root(auth.VerifyCSRF(http.HandlerFunc(s.workerPlayerDelete))))
	// На каких картах искать игроков: галочка типа и все разом.
	mux.Handle("POST /settings/maptypes/{id}/hunt", root(auth.VerifyCSRF(http.HandlerFunc(s.mapTypeHunt))))
	mux.Handle("POST /settings/maptypes/hunt", root(auth.VerifyCSRF(http.HandlerFunc(s.mapTypeHuntAll))))
	mux.Handle("POST /settings/manual", root(auth.VerifyCSRF(http.HandlerFunc(s.manualDataToggle))))
	mux.Handle("POST /settings/traits", root(manualCSRF(s.traitCreate)))
	mux.Handle("POST /settings/traits/{id}", root(manualCSRF(s.traitUpdate)))
	mux.Handle("POST /settings/traits/{id}/delete", root(manualCSRF(s.traitDelete)))
	// Справочник героев обновляется по кнопке: игра его меняет молча,
	// а спрашивать её по таймеру не за чем — новый герой появляется
	// от силы раз в пару месяцев.
	mux.Handle("POST /settings/heroes", root(auth.VerifyCSRF(http.HandlerFunc(s.heroesRefresh))))

	// Смотреть партии может тот, кому рут выдал доступ: право персональное,
	// в лестницу ролей не встроено. Заход в состояние партии игра засчитывает
	// как вход в неё, поэтому раздаётся он поштучно, а не всем подряд.
	games := func(h http.HandlerFunc) http.Handler { return user(auth.RequireGamesAccess(h)) }
	mux.Handle("GET /games", games(s.gamesList))
	// Проверка партии по номеру: сведения о ней сайт отдаёт про любую,
	// заходом в партию это не считается. Роут стоит раньше /games/{id}
	// по правилам мультиплексора — он точнее шаблона с параметром.
	mux.Handle("GET /games/check", games(s.gamesCheck))
	// Поиск карт по лобби: читает снимок воркера, в игру не ходит.
	mux.Handle("GET /games/lobby", games(s.lobbySearch))
	mux.Handle("GET /games/{id}", games(s.gameCard))
	// Состав большой партии, которого страница ждать не стала: дорисовывает
	// уже показанную карту и проверки не тратит, см. gameRoster.
	mux.Handle("GET /games/{id}/roster", games(s.gameRoster))
	// Потери в войнах по газете: считаются по нажатию на вкладке карты,
	// пускают того же, кто видел карту, см. gameLosses.
	mux.Handle("GET /games/{id}/losses", games(s.gameLosses))
	mux.Handle("GET /games/{id}/rankings", games(s.gameRankings))

	// Только рут: он один жмёт кнопки в чужой партии от имени общего
	// аккаунта, выдаёт доступ к разделу и удаляет пользователей и карточки.
	// Сбор коалиций ходит в игру от общего аккаунта, поэтому и рубильник
	// у него рутовый. Роут стоит раньше /games/{id}: он точнее.
	mux.Handle("POST /games/{id}/hero", root(auth.VerifyCSRF(http.HandlerFunc(s.gameHeroToggle))))
	mux.Handle("POST /games/{id}/hero/run", root(auth.VerifyCSRF(http.HandlerFunc(s.gameHeroRun))))
	mux.Handle("POST /games/{id}/hero/money", root(auth.VerifyCSRF(http.HandlerFunc(s.gameHeroMoney))))
	mux.Handle("POST /games/{id}/recruit", root(auth.VerifyCSRF(http.HandlerFunc(s.gameRecruitEverywhere))))
	mux.Handle("POST /games/{id}/switch", root(auth.VerifyCSRF(http.HandlerFunc(s.gameSwitch))))
	mux.Handle("POST /games/{id}/relate", root(auth.VerifyCSRF(http.HandlerFunc(s.gameRightOfWay))))
	mux.Handle("POST /games/{id}/hero/order", root(auth.VerifyCSRF(http.HandlerFunc(s.gameHeroOrder))))
	mux.Handle("POST /games/{id}/hero/plan/{planID}/delete", root(auth.VerifyCSRF(http.HandlerFunc(s.gameHeroPlanRemove))))
	// Заявки на покупку с биржи: правка — записи в базе, покупает воркер.
	mux.Handle("POST /games/{id}/market", root(auth.VerifyCSRF(http.HandlerFunc(s.gameMarketPut))))
	mux.Handle("POST /games/{id}/market/{orderID}/delete", root(auth.VerifyCSRF(http.HandlerFunc(s.gameMarketRemove))))
	mux.Handle("POST /games/{id}/rally", root(auth.VerifyCSRF(http.HandlerFunc(s.gameRallyCity))))
	mux.Handle("POST /games/{id}/rally/now", root(auth.VerifyCSRF(http.HandlerFunc(s.gameRallyNow))))
	mux.Handle("POST /games/{id}/rally/auto", root(auth.VerifyCSRF(http.HandlerFunc(s.gameRallyAuto))))
	// Очередь строительства: её ведёт рут, а здания ставит воркер. Правка
	// очереди в партию не ходит — это записи в нашей базе.
	mux.Handle("POST /games/{id}/build", root(auth.VerifyCSRF(http.HandlerFunc(s.gameBuildAdd))))
	mux.Handle("POST /games/{id}/build/now", root(auth.VerifyCSRF(http.HandlerFunc(s.gameBuildNow))))
	mux.Handle("POST /games/{id}/units", root(auth.VerifyCSRF(http.HandlerFunc(s.gameUnitAdd))))
	mux.Handle("POST /games/{id}/build/{entryID}/move", root(auth.VerifyCSRF(http.HandlerFunc(s.gameBuildMove))))
	mux.Handle("POST /games/{id}/build/{entryID}/delete", root(auth.VerifyCSRF(http.HandlerFunc(s.gameBuildRemove))))
	mux.Handle("POST /users/{id}/games", root(auth.VerifyCSRF(http.HandlerFunc(s.usersSetGamesAccess))))
	mux.Handle("POST /users/{id}/checks", root(auth.VerifyCSRF(http.HandlerFunc(s.usersSetMapChecks))))
	mux.Handle("POST /users/{id}/plan", root(auth.VerifyCSRF(http.HandlerFunc(s.usersSetPlan))))
	mux.Handle("POST /users/{id}/delete", root(auth.VerifyCSRF(http.HandlerFunc(s.usersDelete))))
	// Данные аккаунта — ник, почта, игровой ID — правит только рут: по нику
	// человека узнают, по почте он входит. Смотреть страницу аккаунта может
	// и админ: на ней же его роль, блокировка и пароль.
	mux.Handle("GET /users/{id}/edit", admin(http.HandlerFunc(s.userEditForm)))
	mux.Handle("POST /users/{id}/edit", root(auth.VerifyCSRF(http.HandlerFunc(s.userEditSave))))
	mux.Handle("POST /players/{id}/delete", root(auth.VerifyCSRF(http.HandlerFunc(s.playerDelete))))
	// Поиск игроков в лобби: ходит от общего аккаунта проекта — только руту.
	mux.Handle("POST /players/{id}/hunt", root(auth.VerifyCSRF(http.HandlerFunc(s.playerHunt))))

	// Порядок слоёв: паника ловится снаружи всего, заголовки безопасности
	// ставятся и на ответ об ошибке, а чужой адрес отсекается до того, как
	// мы полезем в базу за сессией. Сжатие — сразу под заголовками: ему
	// всё равно, что за ответ, лишь бы тип и размер того стоили.
	//
	// API расширения идёт мимо проверки происхождения и куки: вход там по
	// токену в заголовке, и обе защиты про куку ему не нужны, см. api.go.
	site := s.crossOrigin(s.auth.Attach(mux))
	api := s.apiHandler()
	routes := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			api.ServeHTTP(w, r)
			return
		}
		site.ServeHTTP(w, r)
	})
	// Настоящий адрес подставляется раньше всех: по нему пишется журнал
	// входов и считаются лимиты входа и регистрации.
	return s.realIP(s.recoverPanic(securityHeaders(compress(s.logRequests(routes)))))
}

// healthz отвечает 200, только если база отвечает: по нему docker
// определяет готовность контейнера.
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	if s.health != nil {
		if err := s.health(ctx); err != nil {
			s.log.Error("проверка живости не прошла", "err", err)
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok"))
}

func currentUser(r *http.Request) *domain.User { return auth.UserFrom(r.Context()) }

func currentSession(r *http.Request) *repo.Session { return auth.SessionFrom(r.Context()) }

func (s *Server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("ошибка обработки запроса", "err", err, "method", r.Method, "path", r.URL.Path)
	http.Error(w, "Внутренняя ошибка сервера", http.StatusInternalServerError)
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.log.Debug("запрос", "method", r.Method, "path", r.URL.Path)
		next.ServeHTTP(w, r)
	})
}

func (s *Server) recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				w.Header().Set("Connection", "close")
				s.log.Error("паника", "recover", rec, "path", r.URL.Path)
				http.Error(w, "Внутренняя ошибка сервера", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// securityHeaders ставит на каждый ответ запреты, которые браузер должен
// узнать до того, как начнёт выполнять страницу. Ни один из них не зависит
// от того, кто пришёл и куда, поэтому стоят они общей прослойкой снаружи —
// в том числе на ответах об ошибках и на статике.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// Админку нельзя показывать в чужом фрейме: иначе поверх неё рисуют
		// свою страницу и ловят клики живого пользователя. frame-ancestors —
		// то же самое для браузеров новее, шлём оба: они не спорят.
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		// Портреты героев отдаёт обработчик, а не файловый сервер, и тип
		// у них из базы. Разглядывать в них скрипт браузеру незачем.
		h.Set("X-Content-Type-Options", "nosniff")
		// Адреса у нас говорящие: /players/42 в заголовке Referer чужого
		// сайта — это уже рассказ о том, за кем мы смотрим.
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// crossOrigin отклоняет изменяющие запросы, пришедшие с чужой страницы.
// Это второй замок рядом с CSRF-токеном, а не замена ему: токен отвечает
// за то, что форму рисовали мы, а эта проверка — за то, что отправляли её
// с нашего адреса. Пригодится, если токен утечёт: комментарии и признаки
// у нас пишут все подряд.
//
// Список своих адресов задавать не нужно. Стандартная библиотека смотрит
// на Sec-Fetch-Site — его ставит сам браузер и со страницы не подделать, —
// а где его нет, сравнивает хост из Origin с хостом запроса.
//
// Запросы вовсе без обоих заголовков она пропускает, считая их
// не браузерными: бота с чужой кукой отсекает сессия, а не эта проверка.
func (s *Server) crossOrigin(next http.Handler) http.Handler {
	p := http.NewCrossOriginProtection()
	p.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Своя админка сюда не попадает никогда, так что это не про то,
		// что увидит человек, а про запись в журнале: кто-то пробовал.
		s.log.Warn("запрос с чужого адреса отклонён",
			"method", r.Method, "path", r.URL.Path,
			"origin", r.Header.Get("Origin"),
			"sec_fetch_site", r.Header.Get("Sec-Fetch-Site"))
		http.Error(w, "Запрос пришёл с чужого адреса", http.StatusForbidden)
	}))
	return p.Handler(next)
}
