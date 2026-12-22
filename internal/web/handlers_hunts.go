package web

import (
	"errors"
	"net/http"
	"strconv"

	"Vendetta_admin/internal/domain"
)

// Поиск игроков в лобби — только руту. Кого ищем, отмечают на карточке
// игрока или на странице воркеров (handlers_workers.go); сам поиск ведёт
// supremacy.Hunter и пишет о находках в телеграм.

// huntHitsShown — сколько последних находок показывать в списке.
const huntHitsShown = 20

// playerHunt включает и выключает поиск игрока с его карточки.
func (s *Server) playerHunt(w http.ResponseWriter, r *http.Request) {
	player, ok := s.loadPlayer(w, r)
	if !ok {
		return
	}
	back := "/players/" + strconv.FormatInt(player.ID, 10)
	if player.GameID == "" {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	if r.PostFormValue("on") == "1" {
		if err := s.hunts.Add(r.Context(), player.GameID, player.Nickname, currentUser(r).ID); err != nil {
			s.serverError(w, r, err)
			return
		}
		s.logAuditOn(r, "hunt.add", "player", player.ID, map[string]any{"nickname": player.Nickname})
	} else {
		id, err := s.hunts.Find(r.Context(), player.GameID)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		if id != 0 {
			if err := s.hunts.Remove(r.Context(), id); err != nil && !errors.Is(err, domain.ErrNotFound) {
				s.serverError(w, r, err)
				return
			}
		}
		s.logAuditOn(r, "hunt.remove", "player", player.ID, map[string]any{"nickname": player.Nickname})
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}
