package web

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"Vendetta_admin/internal/domain"
	"Vendetta_admin/internal/supremacy"
)

// mapTypeRow — строка таблицы уведомлений: тип и сколько таких партий
// сейчас в лобби.
type mapTypeRow struct {
	domain.MapType
	InLobby int
}

func (s *Server) mapTypeRows(ctx context.Context) ([]mapTypeRow, error) {
	types, err := s.mapTypes.List(ctx)
	if err != nil {
		return nil, err
	}
	games, _ := s.lobby.Games()
	open := make(map[domain.MapTypeKey]int)
	for _, g := range games {
		open[g.MapType()]++
	}
	rows := make([]mapTypeRow, len(types))
	for i, t := range types {
		rows[i] = mapTypeRow{MapType: t, InLobby: open[t.MapTypeKey]}
	}
	return rows, nil
}

// mapTypesLive — свежие остатки для открытой таблицы, без самих строк.
func (s *Server) mapTypesLive(w http.ResponseWriter, r *http.Request) {
	rows, err := s.mapTypeRows(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.renderPartial(w, r, "lobby", "maptypes-live", map[string]any{
		"MapTypes": rows, "HuntLoad": huntLoadOf(rows)})
}

// mapTypeSet ставит, о скольких новых партиях этого типа сообщить.
func (s *Server) mapTypeSet(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	n, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("notices")))
	if err != nil || n < 0 || n > domain.MaxMapNotices {
		http.Error(w, "Число уведомлений — от 0 до "+strconv.Itoa(domain.MaxMapNotices), http.StatusBadRequest)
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

	if !hx(r) {
		http.Redirect(w, r, "/games/lobby#maptypes", http.StatusSeeOther)
		return
	}
	s.mapTypesLive(w, r)
}

// huntLoad — во что обходится один проход поиска игроков: состав каждой
// партии — отдельный запрос с паузой в секунду.
type huntLoad struct{ Games, Total int }

func huntLoadOf(rows []mapTypeRow) huntLoad {
	var l huntLoad
	for _, row := range rows {
		l.Total += row.InLobby
		if row.Hunt {
			l.Games += row.InLobby
		}
	}
	return l
}

// mapTypeHunt решает, искать ли игроков на картах этого типа.
func (s *Server) mapTypeHunt(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	on := r.PostFormValue("on") == "1"
	ok, err := s.mapTypes.SetHunt(r.Context(), id, on, currentUser(r).ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.logAuditOn(r, "map_hunt", "map_type", id, map[string]any{"on": on})
	if !hx(r) {
		http.Redirect(w, r, "/games/lobby#maptypes", http.StatusSeeOther)
		return
	}
	s.mapTypesLive(w, r)
}

// mapTypeHuntAll ставит или снимает все галочки разом.
func (s *Server) mapTypeHuntAll(w http.ResponseWriter, r *http.Request) {
	on := r.PostFormValue("on") == "1"
	if err := s.mapTypes.SetHuntAll(r.Context(), on, currentUser(r).ID); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.logAuditOn(r, "map_hunt_all", "settings", 0, map[string]any{"on": on})
	http.Redirect(w, r, "/games/lobby#maptypes", http.StatusSeeOther)
}

// lobbyLangRow — язык лобби: выбран ли и сколько партий дал последний опрос.
type lobbyLangRow struct {
	domain.LobbyLang
	On    bool
	Games int
}

func (s *Server) lobbyLangRows(ctx context.Context) ([]lobbyLangRow, error) {
	chosen, err := s.settings.LobbyLangs(ctx)
	if err != nil {
		return nil, err
	}
	if len(chosen) == 0 && s.lobbyLang != "" {
		chosen = []string{s.lobbyLang}
	}
	count := make(map[string]int)
	games, _ := s.lobby.Games()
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

// lobbyLangsSet запоминает языковые разделы лобби. Ничего не отмечено —
// возвращаемся к разделу из .env.
func (s *Server) lobbyLangsSet(w http.ResponseWriter, r *http.Request) {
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
	if err := s.settings.SetLobbyLangs(r.Context(), langs, currentUser(r).ID); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.logAuditOn(r, "lobby_langs", "settings", 0, map[string]any{"langs": strings.Join(langs, ",")})
	http.Redirect(w, r, "/games/lobby#maptypes", http.StatusSeeOther)
}

// lobbyFilter — условия поиска карт. Нули означают «неважно».
type lobbyFilter struct {
	// Type — карта вместе со скоростью: одно название бывает и x2, и x4.
	Type  domain.MapTypeKey
	Slots int
	Day   int
}

func lobbyFilterFrom(r *http.Request) lobbyFilter {
	q := r.URL.Query()
	// Мусор в числе — то же, что пустое поле: это поиск, а не форма.
	num := func(key string) int {
		n, err := strconv.Atoi(strings.TrimSpace(q.Get(key)))
		if err != nil || n < 0 {
			return 0
		}
		return n
	}
	f := lobbyFilter{Slots: num("slots"), Day: num("day")}
	// «4|[Speed] - The Great War» — так карту отдаёт список на странице.
	if speed, title, ok := strings.Cut(q.Get("type"), "|"); ok && title != "" {
		if n, err := strconv.Atoi(speed); err == nil && n > 0 {
			f.Type = domain.MapTypeKey{Title: title, Speed: n}
		}
	}
	return f
}

func (f lobbyFilter) match(g supremacy.Game) bool {
	key := g.MapType()
	if f.Type.Title != "" && key != f.Type {
		return false
	}
	// Числа игра шлёт строками и не всегда: без числа условие не выполнено.
	if f.Slots > 0 {
		if n, err := strconv.Atoi(g.OpenSlots); err != nil || n < f.Slots {
			return false
		}
	}
	if f.Day > 0 {
		if n, err := strconv.Atoi(g.DayOfGame); err != nil || n > f.Day {
			return false
		}
	}
	return true
}

// lobbyGame — строка найденного.
type lobbyGame struct {
	supremacy.Game
	SpeedX  int
	Started time.Time
}

// lobbySearch — поиск карт среди открытых партий лобби. Руту на той же
// странице — рубильник опроса, языки и уведомления о новых картах.
func (s *Server) lobbySearch(w http.ResponseWriter, r *http.Request) {
	games, at := s.lobby.Games()
	f := lobbyFilterFrom(r)

	var types []domain.MapTypeKey
	var found []lobbyGame
	for _, g := range games {
		key := g.MapType()
		if key.Title != "" {
			types = append(types, key)
		}
		if f.match(g) {
			found = append(found, lobbyGame{Game: g, SpeedX: key.Speed, Started: g.Started()})
		}
	}
	// Выбирать предлагаем из всех известных карт, а не только из тех, что
	// открыты сейчас: список не должен зависеть от последнего опроса.
	if s.mapTypes != nil {
		known, err := s.mapTypes.List(r.Context())
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		for _, t := range known {
			if t.Title != "" {
				types = append(types, t.MapTypeKey)
			}
		}
	}
	// Выбранного типа в лобби могло уже не остаться, но из списка он
	// пропасть не должен: иначе форма молча показала бы «любая».
	if f.Type.Title != "" {
		types = append(types, f.Type)
	}
	slices.SortFunc(types, func(a, b domain.MapTypeKey) int {
		return cmp.Or(strings.Compare(a.Title, b.Title), a.Speed-b.Speed)
	})
	// Свежие сверху: вступать интереснее в начавшиеся недавно.
	slices.SortStableFunc(found, func(a, b lobbyGame) int { return b.Started.Compare(a.Started) })

	on := true
	if s.settings != nil {
		var err error
		if on, err = s.settings.LobbyWatchEnabled(r.Context()); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	data := map[string]any{
		"F": f, "Types": slices.Compact(types),
		"Found": found, "Total": len(games), "At": at, "On": on,
		"NoAccount": s.games == nil, "PollErr": s.lobby.Err(),
	}
	if currentUser(r).IsRoot() && s.mapTypes != nil && s.settings != nil {
		rows, err := s.mapTypeRows(r.Context())
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		langs, err := s.lobbyLangRows(r.Context())
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		data["Lobby"] = map[string]any{"On": on}
		data["MapTypesOn"] = true
		data["MapTypes"] = rows
		data["HuntLoad"] = huntLoadOf(rows)
		data["LobbyLangs"] = langs
		data["MaxMapNotices"] = domain.MaxMapNotices
	}
	s.render(w, r, http.StatusOK, "lobby", data)
}
