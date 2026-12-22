package web

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"Vendetta_admin/internal/domain"
	"Vendetta_admin/internal/i18n"
	"Vendetta_admin/internal/supremacy"
)

func TestLobbyFilter(t *testing.T) {
	g := supremacy.Game{Title: "The Great War", OpenSlots: "10", DayOfGame: "3"}
	for query, want := range map[string]bool{
		"": true, "type=The+Great+War&speed=1&slots=10&day=3": true,
		"type=Europe": false, "speed=4": false, "slots=11": false, "day=2": false,
		"slots=abc": true,
	} {
		f := lobbyFilterFrom(httptest.NewRequest("GET", "/games/lobby?"+query, nil))
		if got := f.match(g); got != want {
			t.Errorf("%q: %v, ожидалось %v", query, got, want)
		}
	}
	// Без числа мест обещать места нельзя.
	if (lobbyFilter{Slots: 1}).match(supremacy.Game{}) {
		t.Error("партия без числа мест прошла условие по местам")
	}
}

func TestMapTypesRender(t *testing.T) {
	tmpls, err := parseSite()
	if err != nil {
		t.Fatal(err)
	}
	row := mapTypeRow{InLobby: 4, MapType: domain.MapType{ID: 7, Quota: 5, Remaining: 2, Hunt: true,
		MapTypeKey: domain.MapTypeKey{Title: "The Great War", Speed: 4}}}
	render := func(page, block string, data map[string]any, want ...string) string {
		t.Helper()
		var buf bytes.Buffer
		if err := tmpls[i18n.RU][page].ExecuteTemplate(&buf, block, data); err != nil {
			t.Fatal(err)
		}
		for _, w := range want {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s/%s: нет %q", page, block, w)
			}
		}
		return buf.String()
	}
	rows := []mapTypeRow{row}
	live := render("settings", "maptypes-live", map[string]any{"MapTypes": rows, "HuntLoad": huntLoadOf(rows)},
		`id="maptype-hunt-7"`, "checked", "партий 4 из 4",
		`id="maptype-left-7" hx-swap-oob="true"`, "<b>2</b> / 5", `id="maptype-lobby-7"`)
	// Поле ввода в обновление не входит: иначе оно стирало бы набранное.
	if strings.Contains(live, `name="notices"`) {
		t.Error("обновление остатков задевает поле ввода")
	}
	page := render("settings", "content", map[string]any{
		"MapTypes": rows, "MapTypesOn": true, "MaxMapNotices": 1000, "CSRFToken": "x", "HuntLoad": huntLoad{},
		"LobbyLangs": []lobbyLangRow{{LobbyLang: domain.LobbyLangs[0], On: true, Games: 3}},
		"MapsTotal":  0, "MapDays": 14}, `action="/settings/maptypes/7"`, "every 10s", "The Great War",
		`action="/settings/maptypes/7/hunt"`, `value="ru" checked`, `action="/settings/langs"`)
	if strings.Contains(page, "hx-swap-oob") {
		t.Error("на самой странице метки обновления быть не должно")
	}
	game := supremacy.Game{GameID: "111", Title: "The Great War", OpenSlots: "9"}
	render("lobby", "content", map[string]any{
		"F": lobbyFilter{Title: "The Great War"}, "Titles": []string{"The Great War"}, "Speeds": []int{1},
		"Found": []lobbyGame{{Game: game, SpeedX: 1}}, "Total": 3, "At": time.Now(), "On": true,
	}, `href="/games/111"`, "Найдено: 1 из 3", `value="The Great War" selected`)
}

func TestHuntLoad(t *testing.T) {
	rows := []mapTypeRow{{InLobby: 4, MapType: domain.MapType{Hunt: true}}, {InLobby: 9}}
	if got := huntLoadOf(rows); got != (huntLoad{Games: 4, Total: 13}) {
		t.Errorf("нагрузка: %+v", got)
	}
}

// Негодный номер возвращает на страницу с объяснением, а не молча.
func TestHuntAddBadID(t *testing.T) {
	r := httptest.NewRequest("POST", "/hunts", strings.NewReader("site_user_id=Dau7er"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	(&Server{}).huntAdd(w, r)
	if got := w.Header().Get("Location"); got != "/games?hunt=badid#hunts" {
		t.Errorf("вернули на %q", got)
	}
}
