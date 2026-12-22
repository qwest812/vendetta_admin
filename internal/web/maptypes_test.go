package web

import (
	"bytes"
	"errors"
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
		"": true, "type=1|The+Great+War&slots=10&day=3": true, "type=4|The+Great+War": false,
		"type=1|Europe": false, "type=мусор": true, "slots=11": false, "day=2": false,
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
	live := render("lobby", "maptypes-live", map[string]any{"MapTypes": rows, "HuntLoad": huntLoadOf(rows)},
		`id="maptype-hunt-7"`, "checked", "партий 4 из 4",
		`id="maptype-left-7" hx-swap-oob="true"`, "<b>2</b> / 5", `id="maptype-lobby-7"`)
	// Поле ввода в обновление не входит: иначе оно стирало бы набранное.
	if strings.Contains(live, `name="notices"`) {
		t.Error("обновление остатков задевает поле ввода")
	}
	page := render("lobby", "content", map[string]any{
		"F": lobbyFilter{}, "At": time.Time{}, "On": true, "Lobby": map[string]any{"On": true}, "CurrentUser": &domain.User{Role: domain.RoleRoot},
		"MapTypes": rows, "MapTypesOn": true, "MaxMapNotices": 1000, "CSRFToken": "x", "HuntLoad": huntLoad{},
		"LobbyLangs": []lobbyLangRow{{LobbyLang: domain.LobbyLangs[0], On: true, Games: 3}},
		"MapsTotal":  0, "MapDays": 14}, `action="/settings/maptypes/7"`, "every 10s", "The Great War",
		`action="/settings/maptypes/7/hunt"`, `<span class="badge fast">⚡ x4</span>`, `value="ru" checked`, `action="/settings/langs"`, `action="/settings/lobby"`, `href="#maptypes"`, `action="/games/lobby"`)
	if strings.Contains(page, "hx-swap-oob") {
		t.Error("на самой странице метки обновления быть не должно")
	}
	game := supremacy.Game{GameID: "111", Title: "The Great War", OpenSlots: "9"}
	plain := render("lobby", "content", map[string]any{
		"F": lobbyFilter{Type: domain.MapTypeKey{Title: "The Great War", Speed: 4}}, "Types": []domain.MapTypeKey{{Title: "The Great War", Speed: 1}, {Title: "The Great War", Speed: 4}},
		"Found": []lobbyGame{{Game: game, SpeedX: 1}}, "Total": 3, "At": time.Now(), "On": true, "CurrentUser": &domain.User{Role: domain.RoleUser},
	}, `href="/games/111"`, "Найдено: 1 из 3", `value="4|The Great War" selected>The Great War · ⚡ x4<`, "The Great War · обычная")
	// Не руту управления не видно.
	if strings.Contains(plain, "/settings/") {
		t.Error("управление уведомлениями показано не руту")
	}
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

// Когда лобби не опрашивается, страница называет причину; подробности
// отказа — только руту.
func TestLobbyPageTellsWhyEmpty(t *testing.T) {
	tmpls, err := parseSite()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name      string
		role      domain.Role
		noAccount bool
		pollErr   error
		want      string
		deny      string
	}{
		{"ещё не опрашивали", domain.RoleUser, false, nil, "ещё не опрашивали", "не удался"},
		{"нет аккаунта", domain.RoleUser, true, nil, "аккаунт не настроен", "ещё не опрашивали"},
		{"отказ, рут", domain.RoleRoot, false, errors.New("http 502"), "http 502", "ещё не опрашивали"},
		{"отказ, не рут", domain.RoleUser, false, errors.New("http 502"), "не удался", "http 502"},
	} {
		var buf bytes.Buffer
		if err := tmpls[i18n.RU]["lobby"].ExecuteTemplate(&buf, "content", map[string]any{
			"F": lobbyFilter{}, "Total": 0, "At": time.Time{}, "On": true,
			"NoAccount": tt.noAccount, "PollErr": tt.pollErr, "CurrentUser": &domain.User{Role: tt.role},
		}); err != nil {
			t.Fatal(err)
		}
		if got := buf.String(); !strings.Contains(got, tt.want) || strings.Contains(got, tt.deny) {
			t.Errorf("%s: нужно %q без %q", tt.name, tt.want, tt.deny)
		}
	}
}
