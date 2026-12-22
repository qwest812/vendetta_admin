package web

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"Vendetta_admin/internal/domain"
)

// Воркеры лобби — только руту. На карту: сообщить о стольких новых партиях,
// сколько заказано (счётчик в supremacy_map_types). На игрока: сообщать
// о каждой партии, где он появился, пока воркер не удалят.

// workersPage — куда возвращаемся после любого действия.
const workersPage = "/games/lobby"

// playersHinted — сколько игроков подсказывать при вводе.
const playersHinted = 10

var (
	// siteUserID — номер игрока на сайте: только цифры.
	siteUserID = regexp.MustCompile(`^[0-9]{1,12}$`)
	// hintedPlayer — игрок, выбранный из подсказки: «Dau7er (ID 123)».
	hintedPlayer = regexp.MustCompile(`^(.*) \(ID ([0-9]{1,12})\)$`)
)

// workerRows дополняет данные страницы списком воркеров.
func (s *Server) workerRows(ctx context.Context, data map[string]any) error {
	types, err := s.mapTypes.List(ctx)
	if err != nil {
		return err
	}
	var maps []domain.MapType
	for _, t := range types {
		if t.Quota > 0 {
			maps = append(maps, t)
		}
	}
	players, err := s.hunts.Targets(ctx)
	if err != nil {
		return err
	}
	hits, err := s.hunts.Hits(ctx, huntHitsShown)
	if err != nil {
		return err
	}
	data["MapWorkers"], data["Players"], data["Hits"] = maps, players, hits
	return nil
}

// workersLive — свежий список для открытой страницы.
func (s *Server) workersLive(w http.ResponseWriter, r *http.Request) {
	data := map[string]any{}
	if err := s.workerRows(r.Context(), data); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.renderPartial(w, r, "lobby", "workers-list", data)
}

func workersBack(w http.ResponseWriter, r *http.Request, fail string) {
	to := workersPage
	if fail != "" {
		to += "?worker=" + fail
	}
	http.Redirect(w, r, to+"#workers", http.StatusSeeOther)
}

// workerMapAdd ставит воркера на карту. Уже стоящий начинает счёт заново.
func (s *Server) workerMapAdd(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("notices")))
	if err != nil || n < 1 || n > domain.MaxMapNotices {
		workersBack(w, r, "count")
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
	workersBack(w, r, "")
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
			workersBack(w, r, "player")
			return
		}
		found, err := s.players.Search(r.Context(), nick, searchLimit)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		p, fail := pickPlayer(found, nick)
		if fail != "" {
			workersBack(w, r, fail)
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
	workersBack(w, r, "")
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
	workersBack(w, r, "")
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
	s.renderPartial(w, r, "lobby", "worker-players", map[string]any{"Found": hints})
}
