package web

import (
	"bytes"
	"errors"
	"net/http"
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
	live := render("workers_players", "maptypes-live", map[string]any{"MapTypes": rows, "HuntLoad": huntLoadOf(rows)},
		`id="maptype-hunt-7"`, "checked", "партий 4 из 4", "hx-swap-oob")
	if strings.Contains(live, "<form") {
		t.Error("в обновлении галочек лишние формы")
	}
	done := domain.MapType{ID: 8, Quota: 3, MapTypeKey: domain.MapTypeKey{Title: "Europe 1914", Speed: 1}}
	langs := []lobbyLangRow{{LobbyLang: domain.LobbyLangs[0], On: true, Games: 3}}
	maps := map[string]any{"On": true, "WorkerErr": "count", "TelegramOn": false, "CSRFToken": "x",
		"MapWorkers": []domain.MapType{row.MapType, done}, "MapTypes": []domain.MapType{row.MapType},
		"MaxMapNotices": 1000, "Langs": langs}
	html := render("workers_maps", "content", maps,
		`action="/workers/maps"`, `<option value="7">The Great War · ⚡ x4</option>`,
		"<b>2</b> / 5", "готово", `action="/workers/maps/7/delete"`, "от 1 до 1000",
		"every 10s", "Телеграм-бот не настроен", `value="ru" checked`,
		`action="/workers/maps/langs"`, `action="/settings/lobby"`)
	if strings.Contains(html, "/workers/players") {
		t.Error("на странице поиска игр осталось про игроков")
	}
	players := map[string]any{"On": false, "WorkerErr": "many", "TelegramOn": true, "CSRFToken": "x",
		"PollErr": errors.New("http 502"),
		"Players": []domain.HuntTarget{{ID: 5, SiteUserID: "123", Nickname: "Dau7er"}}, "Hits": nil,
		"MapTypes": rows, "HuntLoad": huntLoad{}, "Langs": langs}
	html = render("workers_players", "content", players,
		`action="/workers/players"`, `list="worker-players"`, `hx-get="/workers/players/hints"`,
		"Dau7er", "ID 123", "пока не удалите", `action="/workers/players/5/delete"`,
		"с таким ником несколько", "Поиск игроков остановлен", "http 502",
		`action="/settings/maptypes/7/hunt"`, `value="ru" checked`,
		`action="/workers/players/langs"`, `action="/workers/players/watch"`)
	if strings.Contains(html, "/workers/maps") || strings.Contains(html, "hx-swap-oob") {
		t.Error("на странице поиска игрока лишнее")
	}
	// Списки обновляются целиком, поэтому полей ввода в них быть не должно:
	// обновление стирало бы набранное.
	for _, list := range []string{render("workers_maps", "map-workers", maps, `id="workers-list"`),
		render("workers_players", "player-workers", players, `id="workers-list"`)} {
		if strings.Contains(list, `type="text"`) || strings.Contains(list, "<select") {
			t.Error("в обновляемом списке есть поля ввода")
		}
	}
	game := supremacy.Game{GameID: "111", Title: "The Great War", OpenSlots: "9"}
	plain := render("lobby", "content", map[string]any{
		"F": lobbyFilter{Type: domain.MapTypeKey{Title: "The Great War", Speed: 4}}, "Types": []domain.MapTypeKey{{Title: "The Great War", Speed: 1}, {Title: "The Great War", Speed: 4}},
		"Found": []lobbyGame{{Game: game, SpeedX: 1}}, "Total": 3, "At": time.Now(), "On": true, "CurrentUser": &domain.User{Role: domain.RoleUser},
	}, `href="/games/111"`, "Найдено: 1 из 3", `value="4|The Great War" selected>The Great War · ⚡ x4<`, "The Great War · обычная")
	// Не руту воркеров не видно, а поиск есть.
	if strings.Contains(plain, "/settings/") || strings.Contains(plain, "/workers") || !strings.Contains(plain, `id="search"`) {
		t.Error("страница не рута: видно управление или нет поиска")
	}
}

func TestHuntLoad(t *testing.T) {
	rows := []mapTypeRow{{InLobby: 4, MapType: domain.MapType{Hunt: true}}, {InLobby: 9}}
	if got := huntLoadOf(rows); got != (huntLoad{Games: 4, Total: 13}) {
		t.Errorf("нагрузка: %+v", got)
	}
}

// Негодный ввод возвращает на страницу с объяснением, а не молча.
func TestWorkerAddBadInput(t *testing.T) {
	post := func(path, body string, h func(*Server, http.ResponseWriter, *http.Request)) string {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h(&Server{}, w, r)
		return w.Header().Get("Location")
	}
	for _, n := range []string{"", "0", "-1", "1001", "abc"} {
		if got := post("/workers/maps", "map=7&notices="+n, (*Server).workerMapAdd); got != "/workers/maps?worker=count" {
			t.Errorf("число %q: вернули на %q", n, got)
		}
	}
	if got := post("/workers/players", "player=+", (*Server).workerPlayerAdd); got != "/workers/players?worker=player" {
		t.Errorf("пустой игрок: вернули на %q", got)
	}
}

func TestWorkerPlayer(t *testing.T) {
	for q, want := range map[string][2]string{
		"Dau7er (ID 123)": {"123", "Dau7er"}, " 123 ": {"123", ""}, "Dau7er": {"", "Dau7er"},
		"a (ID x)": {"", "a (ID x)"}, "": {"", ""},
	} {
		if id, nick := parseWorkerPlayer(q); id != want[0] || nick != want[1] {
			t.Errorf("%q: %q %q", q, id, nick)
		}
	}
	found := []*domain.Player{{Nickname: "Sova", GameID: "1"}, {Nickname: "sova2", GameID: "2"},
		{Nickname: "Lis", GameID: ""}, {Nickname: "Tor", GameID: "3"}, {Nickname: "tor", GameID: "4"}}
	for nick, want := range map[string]string{"sova": "", "Lis": "player", "нет": "player", "Tor": "many"} {
		p, fail := pickPlayer(found, nick)
		if fail != want || (fail == "" && p.GameID != "1") {
			t.Errorf("%q: %v %q", nick, p, fail)
		}
	}
}

// Когда лобби не опрашивается, страница называет причину, но подробностей
// отказа не выдаёт: они — руту, на странице «Поиск игр».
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
