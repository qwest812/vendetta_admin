package web

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"Vendetta_admin/internal/domain"
	"Vendetta_admin/internal/repo"
	"Vendetta_admin/internal/supremacy"
)

// Воркеры лобби — только руту. На карту: сообщить о стольких новых партиях,
// сколько заказано (счётчик в supremacy_map_types). На игрока: сообщать
// о каждой партии, где он появился, пока воркер не удалят.

// playersHinted — сколько игроков подсказывать при вводе.
const playersHinted = 10

var (
	// siteUserID — номер игрока на сайте: только цифры.
	siteUserID = regexp.MustCompile(`^[0-9]{1,12}$`)
	// hintedPlayer — игрок, выбранный из подсказки: «Dau7er (ID 123)».
	hintedPlayer = regexp.MustCompile(`^(.*) \(ID ([0-9]{1,12})\)$`)
)

// Страницы у воркеров разные, и настройки у каждой свои.
const (
	mapWorkersPage    = "/workers/maps"
	playerWorkersPage = "/workers/players"
)

// workersReady — есть ли где хранить воркеров.
func (s *Server) workersReady() bool {
	return s.mapTypes != nil && s.settings != nil && s.hunts != nil
}

// mapWorkers — воркеры на карты: и работающие, и закончившие.
func mapWorkers(types []domain.MapType) []domain.MapType {
	var out []domain.MapType
	for _, t := range types {
		if t.Quota > 0 {
			out = append(out, t)
		}
	}
	return out
}

// workerMaps — страница «Поиск игр».
func (s *Server) workerMaps(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	types, err := s.mapTypes.List(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	on, err := s.settings.LobbyWatchEnabled(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	langs, err := s.lobbyLangRows(ctx, repo.SettingLobbyLangs, s.lobby)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	workers := mapWorkers(types)
	// Список для выбора — по названию, а не «сначала активные».
	slices.SortStableFunc(types, func(a, b domain.MapType) int { return strings.Compare(a.Title, b.Title) })
	s.render(w, r, http.StatusOK, "workers_maps", map[string]any{
		"MapWorkers": workers, "MapTypes": types, "Langs": langs, "On": on,
		"NoAccount": s.games == nil, "PollErr": s.lobby.Err(), "TelegramOn": s.telegramOn,
		"WorkerErr": r.URL.Query().Get("worker"), "MaxMapNotices": domain.MaxMapNotices,
	})
}

// workerMapsLive — свежий список для открытой страницы.
func (s *Server) workerMapsLive(w http.ResponseWriter, r *http.Request) {
	types, err := s.mapTypes.List(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.renderPartial(w, r, "workers_maps", "map-workers", map[string]any{"MapWorkers": mapWorkers(types)})
}

// playerWorkers — кого ищем и где уже нашли.
func (s *Server) playerWorkers(ctx context.Context) (map[string]any, error) {
	players, err := s.hunts.Targets(ctx)
	if err != nil {
		return nil, err
	}
	hits, err := s.hunts.Hits(ctx, huntHitsShown)
	if err != nil {
		return nil, err
	}
	return map[string]any{"Players": players, "Hits": hits}, nil
}

// workerPlayers — страница «Поиск игрока».
func (s *Server) workerPlayers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	data, err := s.playerWorkers(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	rows, err := s.mapTypeRows(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	on, err := s.settings.HuntWatchEnabled(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	langs, err := s.lobbyLangRows(ctx, repo.SettingHuntLangs, s.huntLobby)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	slices.SortStableFunc(rows, func(a, b mapTypeRow) int { return strings.Compare(a.Title, b.Title) })
	data["MapTypes"], data["HuntLoad"] = rows, huntLoadOf(rows)
	data["Langs"], data["On"] = langs, on
	data["NoAccount"], data["PollErr"] = s.games == nil, s.huntLobby.Err()
	data["TelegramOn"] = s.telegramOn
	data["WorkerErr"] = r.URL.Query().Get("worker")
	s.render(w, r, http.StatusOK, "workers_players", data)
}

// workerPlayersLive — свежий список для открытой страницы.
func (s *Server) workerPlayersLive(w http.ResponseWriter, r *http.Request) {
	data, err := s.playerWorkers(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.renderPartial(w, r, "workers_players", "player-workers", data)
}

func workersBack(w http.ResponseWriter, r *http.Request, page, fail string) {
	if fail != "" {
		page += "?worker=" + fail
	}
	http.Redirect(w, r, page, http.StatusSeeOther)
}

// workerSwitch — рубильник одного из поисков, с записью в журнал.
func (s *Server) workerSwitch(key, page string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		on := r.PostFormValue("on") == "1"
		me := currentUser(r)
		if err := s.settings.SetBool(r.Context(), key, on, me.ID); err != nil {
			s.serverError(w, r, err)
			return
		}
		s.log.Info("поиск в лобби переключён", "какой", key, "включён", on, "user_id", me.ID)
		s.logAuditOn(r, key, "settings", 0, map[string]any{"on": on})
		http.Redirect(w, r, page+"#settings", http.StatusSeeOther)
	}
}

// lobbyLangRow — язык лобби: выбран ли и сколько партий дал последний опрос.
type lobbyLangRow struct {
	domain.LobbyLang
	On    bool
	Games int
}

func (s *Server) lobbyLangRows(ctx context.Context, key string, lobby *supremacy.LobbySnapshot) ([]lobbyLangRow, error) {
	chosen, err := s.settings.Langs(ctx, key)
	if err != nil {
		return nil, err
	}
	if len(chosen) == 0 && s.lobbyLang != "" {
		chosen = []string{s.lobbyLang}
	}
	count := make(map[string]int)
	games, _ := lobby.Games()
	for _, g := range games {
		count[g.LobbyLang()]++
	}
	var rows []lobbyLangRow
	for _, l := range s.lobbyLangOptions() {
		rows = append(rows, lobbyLangRow{LobbyLang: l, On: slices.Contains(chosen, l.Code), Games: count[l.Code]})
	}
	return rows, nil
}

// lobbyLangOptions — из чего выбирать: языки игры и тот, что задан в .env,
// если его среди них нет.
func (s *Server) lobbyLangOptions() []domain.LobbyLang {
	out := slices.Clone(domain.LobbyLangs)
	if s.lobbyLang != "" && !slices.ContainsFunc(out, func(l domain.LobbyLang) bool { return l.Code == s.lobbyLang }) {
		out = append(out, domain.LobbyLang{Code: s.lobbyLang, Name: s.lobbyLang})
	}
	return out
}

// workerLangs запоминает языковые разделы одного из поисков. Ничего
// не отмечено — возвращаемся к разделу из .env.
func (s *Server) workerLangs(key, page string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Форма не разобралась", http.StatusBadRequest)
			return
		}
		var langs []string
		for _, l := range s.lobbyLangOptions() {
			if slices.Contains(r.PostForm["lang"], l.Code) {
				langs = append(langs, l.Code)
			}
		}
		if err := s.settings.SetLangs(r.Context(), key, langs, currentUser(r).ID); err != nil {
			s.serverError(w, r, err)
			return
		}
		s.logAuditOn(r, key, "settings", 0, map[string]any{"langs": strings.Join(langs, ",")})
		http.Redirect(w, r, page+"#settings", http.StatusSeeOther)
	}
}

// workerMapAdd ставит воркера на карту. Уже стоящий начинает счёт заново.
func (s *Server) workerMapAdd(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("notices")))
	if err != nil || n < 1 || n > domain.MaxMapNotices {
		workersBack(w, r, mapWorkersPage, "count")
		return
	}
	s.setMapNotices(w, r, r.PostFormValue("map"), n)
}

// workerMapDelete снимает воркера с карты.
func (s *Server) workerMapDelete(w http.ResponseWriter, r *http.Request) {
	s.setMapNotices(w, r, r.PathValue("id"), 0)
}

func (s *Server) setMapNotices(w http.ResponseWriter, r *http.Request, rawID string, n int) {
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ok, err := s.mapTypes.SetNotices(r.Context(), id, n, currentUser(r).ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.logAuditOn(r, "map_notices", "map_type", id, map[string]any{"notices": n})
	workersBack(w, r, mapWorkersPage, "")
}

// parseWorkerPlayer понимает подсказку «ник (ID номер)» и голый номер.
// Пустой номер — написан ник, его ищут в базе.
func parseWorkerPlayer(q string) (siteID, nick string) {
	q = strings.TrimSpace(q)
	if m := hintedPlayer.FindStringSubmatch(q); m != nil {
		return m[2], strings.TrimSpace(m[1])
	}
	if siteUserID.MatchString(q) {
		return q, ""
	}
	return "", q
}

// pickPlayer выбирает из найденных того, чей ник совпал целиком. Без номера
// на сайте искать в лобби не по чему, такие карточки не годятся.
// fail — код ошибки для страницы.
func pickPlayer(found []*domain.Player, nick string) (p *domain.Player, fail string) {
	for _, f := range found {
		if !strings.EqualFold(f.Nickname, nick) || !siteUserID.MatchString(f.GameID) {
			continue
		}
		if p != nil {
			return nil, "many"
		}
		p = f
	}
	if p == nil {
		return nil, "player"
	}
	return p, ""
}

// workerPlayerAdd ставит воркера на игрока.
func (s *Server) workerPlayerAdd(w http.ResponseWriter, r *http.Request) {
	id, nick := parseWorkerPlayer(r.PostFormValue("player"))
	if id == "" {
		if nick == "" {
			workersBack(w, r, playerWorkersPage, "player")
			return
		}
		found, err := s.players.Search(r.Context(), nick, searchLimit)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		p, fail := pickPlayer(found, nick)
		if fail != "" {
			workersBack(w, r, playerWorkersPage, fail)
			return
		}
		id, nick = p.GameID, p.Nickname
	} else if nick == "" {
		// Ввели номер: ник для списка берём из базы, если игрок там есть.
		known, err := s.players.ByGameIDs(r.Context(), []string{id})
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		if p := known[id]; p != nil {
			nick = p.Nickname
		}
	}
	if err := s.hunts.Add(r.Context(), id, nick, currentUser(r).ID); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.logAudit(r, "hunt.add", 0, map[string]any{"site_user_id": id, "nickname": nick})
	workersBack(w, r, playerWorkersPage, "")
}

// workerPlayerDelete снимает воркера с игрока.
func (s *Server) workerPlayerDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.hunts.Remove(r.Context(), id); err != nil && !errors.Is(err, domain.ErrNotFound) {
		s.serverError(w, r, err)
		return
	}
	s.logAudit(r, "hunt.remove", id, map[string]any{"target": id})
	workersBack(w, r, playerWorkersPage, "")
}

// workerPlayerHints подсказывает игроков из базы по мере ввода.
func (s *Server) workerPlayerHints(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("player"))
	var hints []string
	if len([]rune(q)) >= 2 && !hintedPlayer.MatchString(q) {
		found, err := s.players.Search(r.Context(), q, playersHinted)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		for _, p := range found {
			if siteUserID.MatchString(p.GameID) {
				hints = append(hints, p.Nickname+" (ID "+p.GameID+")")
			}
		}
	}
	s.renderPartial(w, r, "workers_players", "worker-players", map[string]any{"Found": hints})
}
