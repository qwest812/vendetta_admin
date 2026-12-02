package supremacy

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// Формы взяты с живого игрового сервера: у суши «p» есть владелец «o»,
// у моря «sp» его нет вовсе, а имена и мораль приходят в «n» и «m».
const gameStateFixture = `{
 "timeStamp": "1788984426329",
 "states": {
  "1": {"players": {
    "-1": {"playerID": -1, "nationName": "", "userName": ""},
    "12": {"playerID": 12, "nationName": "Греция", "userName": "Dau7er", "capitalID": 430, "teamID": 3, "premiumUser": true},
    "29": {"playerID": 29, "nationName": "Франция", "userName": "AI", "computerPlayer": true, "defeated": true, "banned": true}
  },
  "teams": {
    "3": {"teamID": 3, "name": "КСГ", "primaryColor": "rgba(120,90,120,255)", "disbanded": false},
    "4": {"teamID": 4, "name": "Распущенная", "primaryColor": "rgba(10,20,30,255)", "disbanded": true}
  }},
  "6": {"armies": {
    "17000885": {"id": 17000885, "o": 12, "s": 25, "l": 500, "u": [
      {"@c": "u", "t": 50617, "s": 1, "n": []},
      {"@c": "u", "t": 2, "s": 24}
    ]},
    "17000886": {"id": 17000886, "o": 29, "s": 3, "l": 501, "u": [{"@c": "u", "t": 2, "s": 3}],
      "c": [{"@c": "dwc", "waitSeconds": 10800, "execTime": 1788993987980}]}
  }},
  "11": {"allUnitTypes": {
    "50617": {"unitTypeId": 50617, "unitName": "Фиона «Мейв» Портер",
              "ratingConfig": {"unitRoles": ["DEPLOY_INFANTRY"]}},
    "2": {"unitTypeId": 2, "unitName": "Пехота", "ratingConfig": {"unitRoles": []}}
  }},
  "3": {"map": {"locations": [
    {"@c": "p", "id": 430, "n": "Афины", "o": 12, "m": 100},
    {"@c": "p", "id": 431, "n": "Лариса", "o": 12, "m": 87.5},
    {"@c": "p", "id": 500, "n": "Париж", "o": 29, "m": 60},
    {"@c": "p", "id": 501, "n": "Ничьё", "m": 50},
    {"@c": "sp", "id": 900, "n": "Эгейское море"}
  ]}},
  "12": {"dayOfGame": 13}
 }
}`

func TestGameStateBuild(t *testing.T) {
	var resp gameStateResponse
	if err := json.Unmarshal([]byte(gameStateFixture), &resp); err != nil {
		t.Fatalf("разбор: %v", err)
	}

	g, err := resp.build("10886819", 12)
	if err != nil {
		t.Fatalf("сборка: %v", err)
	}

	if g.Day != 13 {
		t.Errorf("день = %d, ожидался 13", g.Day)
	}
	// Суша попадает в список целиком, включая ничейную (Owner = 0) — без
	// неё не нарисовать карту. Море не попадает, служебный игрок -1 тоже.
	if len(g.Provinces) != 4 {
		t.Errorf("провинций = %d, ожидалось 4 (вся суша)", len(g.Provinces))
	}
	for _, p := range g.Provinces {
		if p.Name == "Ничьё" && p.Owner != 0 {
			t.Errorf("у ничейной провинции владелец %d", p.Owner)
		}
	}
	if _, ok := g.Players[-1]; ok {
		t.Error("служебный игрок -1 не должен попадать в список")
	}
	if got := g.Players[12].Nation; got != "Греция" {
		t.Errorf("страна = %q", got)
	}
	if !g.Players[29].IsAI || !g.Players[29].Defeated {
		t.Error("ИИ и поражение должны читаться из профиля")
	}
	// Бан — свойство аккаунта, игра сообщает его тем же профилем.
	if !g.Players[29].Banned || g.Players[12].Banned {
		t.Errorf("бан: у 29 = %v, у 12 = %v", g.Players[29].Banned, g.Players[12].Banned)
	}
	// Премиум игра сообщает про всех участников партии, а не только
	// про нас: у соперника он виден так же.
	if !g.Players[12].Premium || g.Players[29].Premium {
		t.Errorf("премиум: у 12 = %v, у 29 = %v", g.Players[12].Premium, g.Players[29].Premium)
	}

	mine := g.Owned(12)
	if len(mine) != 2 {
		t.Fatalf("своих провинций = %d, ожидалось 2", len(mine))
	}
	if !mine[0].Capital {
		t.Error("столица должна отмечаться по capitalID игрока")
	}
	if mine[1].Capital {
		t.Error("обычная провинция отмечена столицей")
	}
	if mine[1].Morale != 87.5 {
		t.Errorf("мораль = %v, ожидалось 87.5 (игра шлёт и дробные)", mine[1].Morale)
	}
}

// Коалиции игра отдаёт рядом с игроками: у игрока только номер, название
// и цвет лежат в отдельном списке. Распущенные в него попадать не должны —
// состоять в них уже нельзя.
func TestGameStateBuildTeams(t *testing.T) {
	var resp gameStateResponse
	if err := json.Unmarshal([]byte(gameStateFixture), &resp); err != nil {
		t.Fatalf("разбор: %v", err)
	}

	g, err := resp.build("10886819", 12)
	if err != nil {
		t.Fatalf("сборка: %v", err)
	}

	if len(g.Teams) != 1 {
		t.Fatalf("коалиций = %d, ожидалась одна живая: %+v", len(g.Teams), g.Teams)
	}
	team, ok := g.Teams[3]
	if !ok || team.Name != "КСГ" || team.Color != "rgb(120,90,120)" {
		t.Errorf("коалиция = %+v, ok=%v", team, ok)
	}
	if got := g.Players[12].TeamID; got != 3 {
		t.Errorf("коалиция игрока = %d, ожидалась 3", got)
	}
	// Кто ни в какой коалиции не состоит, получает ноль — это и есть
	// «сам по себе», отдельного признака у игры нет.
	if got := g.Players[29].TeamID; got != 0 {
		t.Errorf("коалиция одиночки = %d, ожидался ноль", got)
	}
}

// Наблюдателем игра отдаёт то же состояние, только своего игрока в нём нет:
// сборка должна пережить playerID = 0 и сохранить всё остальное, включая
// коалиции — ради них наблюдательный режим и нужен.
func TestGameStateBuildAsObserver(t *testing.T) {
	var resp gameStateResponse
	if err := json.Unmarshal([]byte(gameStateFixture), &resp); err != nil {
		t.Fatalf("разбор: %v", err)
	}

	g, err := resp.build("10886819", 0)
	if err != nil {
		t.Fatalf("сборка: %v", err)
	}

	if g.Me != 0 {
		t.Errorf("свой игрок = %d, у наблюдателя его быть не должно", g.Me)
	}
	if len(g.Teams) != 1 || g.Teams[3].Name != "КСГ" {
		t.Errorf("коалиции наблюдателю не достались: %+v", g.Teams)
	}
	if len(g.Players) == 0 || len(g.Provinces) == 0 {
		t.Errorf("пустое состояние: игроков %d, провинций %d", len(g.Players), len(g.Provinces))
	}
	// Своей армии у наблюдателя нет, и героиню он искать не должен: иначе
	// ничейный владелец сошёл бы за нас.
	if _, _, ok := g.DeployArmy(); ok {
		t.Error("у наблюдателя нашлась своя армия с героиней")
	}
}

// Анонимный раунд страница узнаёт из состояния, не дожидаясь сайта: от этого
// зависит, можно ли показывать карту. Фича лежит в свойствах партии под
// номером 6, и важен её флаг enabled, а не само наличие — у обычной партии
// она тоже есть, только выключена.
func TestGameStateBuildAnonymous(t *testing.T) {
	info := func(enabled bool) string {
		return fmt.Sprintf(`{"states":{
			"3":{"map":{"mapID":"51","locations":[{"@c":"p","id":1,"n":"Афины","o":0}]}},
			"12":{"dayOfGame":3,"gameFeatures":{"idFeatures":{
				"1":{"enabled":false,"featureID":1},
				"6":{"@c":"ultshared.gamefeatures.UltAnonymousGameFeature","enabled":%v,"value":0,"featureID":6}
			}}}}}`, enabled)
	}
	for _, c := range []struct {
		name string
		body string
		want bool
	}{
		{"включена", info(true), true},
		{"выключена", info(false), false},
		{"свойств нет вовсе", `{"states":{"3":{"map":{"locations":[{"@c":"p","id":1,"n":"Афины"}]}},"12":{"dayOfGame":3}}}`, false},
	} {
		var resp gameStateResponse
		if err := json.Unmarshal([]byte(c.body), &resp); err != nil {
			t.Fatalf("%s: разбор: %v", c.name, err)
		}
		g, err := resp.build("1", 0)
		if err != nil {
			t.Fatalf("%s: сборка: %v", c.name, err)
		}
		if g.Anonymous != c.want {
			t.Errorf("%s: анонимная = %v, ждали %v", c.name, g.Anonymous, c.want)
		}
	}
}

// Без карты отчёт был бы пустым и выглядел бы как «мы ничем не владеем» —
// это худший исход, поэтому такой ответ считается ошибкой.
func TestGameStateBuildWithoutMap(t *testing.T) {
	var resp gameStateResponse
	if err := json.Unmarshal([]byte(`{"states":{"12":{"dayOfGame":1}}}`), &resp); err != nil {
		t.Fatalf("разбор: %v", err)
	}
	if _, err := resp.build("1", 12); err == nil {
		t.Error("ожидалась ошибка на ответе без карты")
	}
}

// Часы сервера приходят то строкой, то числом (партия 10969529): ни то,
// ни другое не должно ломать вход в партию.
func TestGameStateTimeStampEitherForm(t *testing.T) {
	for _, raw := range []string{`"1788984426329"`, `1788984426329`} {
		var resp gameStateResponse
		if err := json.Unmarshal([]byte(`{"timeStamp":`+raw+`}`), &resp); err != nil {
			t.Fatalf("%s: разбор: %v", raw, err)
		}
		if resp.TimeStamp != 1788984426329 {
			t.Errorf("%s: timeStamp = %d", raw, resp.TimeStamp)
		}
	}
}

// Игру обновляют без нас: на устаревшей версии клиента сервер отвечает
// исключением, в котором и назван нужный номер.
func TestGSExceptionVersion(t *testing.T) {
	e := &gsException{
		class: "ultshared.UltClientVersionMismatchException",
		detail: "Client version mismatch. User client/version for s1914-client-mobile: #316, " +
			"Deployed client version s1914-client-mobile_live: #317",
	}
	if got := e.version(); got != "317" {
		t.Errorf("версия = %q, ожидалось 317", got)
	}

	other := &gsException{class: "ultshared.UltNoSuchGameException", detail: "no game"}
	if got := other.version(); got != "" {
		t.Errorf("на чужом отказе версия не выводится, получили %q", got)
	}
}

// Армию с героиней ищем по роли DEPLOY_INFANTRY, а не по конкретному номеру
// типа: в другой партии он будет другим.
func TestDeployArmyFindsHero(t *testing.T) {
	var resp gameStateResponse
	if err := json.Unmarshal([]byte(gameStateFixture), &resp); err != nil {
		t.Fatalf("разбор: %v", err)
	}
	g, err := resp.build("10886819", 12)
	if err != nil {
		t.Fatalf("сборка: %v", err)
	}

	army, hero, ok := g.DeployArmy()
	if !ok {
		t.Fatal("армия с героиней не нашлась")
	}
	if army.ID != 17000885 {
		t.Errorf("армия = %d, ожидалась 17000885", army.ID)
	}
	if hero != "Фиона «Мейв» Портер" {
		t.Errorf("герой = %q", hero)
	}

	// Чужая армия с такой же пехотой не должна приниматься за нашу.
	g.Me = 29
	if _, _, ok := g.DeployArmy(); ok {
		t.Error("у игрока 29 героини нет, а армия нашлась")
	}
}

// Тело команды сверено с запросом живого клиента: игра ждёт армию
// в сокращённом виде, пустую команду duc и поле n только у героини.
func TestArmyWireMatchesClient(t *testing.T) {
	var resp gameStateResponse
	if err := json.Unmarshal([]byte(gameStateFixture), &resp); err != nil {
		t.Fatalf("разбор: %v", err)
	}
	g, _ := resp.build("10886819", 12)
	army, _, _ := g.DeployArmy()

	got, err := json.Marshal(armyWire(army, deployCommands()))
	if err != nil {
		t.Fatalf("сборка тела: %v", err)
	}
	const want = `{"@c":"a","ag":0,"au":0,"c":[{"@c":"duc"}],"fm":0,"id":17000885,"o":12,"s":25,` +
		`"u":[{"@c":"u","n":[],"s":1,"t":50617},{"@c":"u","s":24,"t":2}]}`
	if string(got) != want {
		t.Errorf("тело команды:\n получили %s\n ожидалось %s", got, want)
	}
}

// Идущее размещение видно по команде dwc: пока она стоит, героиня занята,
// и повторное нажатие только соврало бы об успехе.
func TestArmyDeployingIsSeen(t *testing.T) {
	var resp gameStateResponse
	if err := json.Unmarshal([]byte(gameStateFixture), &resp); err != nil {
		t.Fatalf("разбор: %v", err)
	}
	g, err := resp.build("10886819", 12)
	if err != nil {
		t.Fatalf("сборка: %v", err)
	}

	var busy, idle *Army
	for i := range g.Armies {
		if g.Armies[i].ID == 17000886 {
			busy = &g.Armies[i]
		}
		if g.Armies[i].ID == 17000885 {
			idle = &g.Armies[i]
		}
	}
	if busy == nil || !busy.Deploying {
		t.Fatal("армия с командой dwc должна считаться размещающейся")
	}
	// 1788993987980 - 1788984426329 ≈ 159 минут по часам сервера.
	if mins := int(busy.DeployLeft.Minutes()); mins != 159 {
		t.Errorf("остаток = %d мин, ожидалось 159", mins)
	}
	if idle == nil || idle.Deploying {
		t.Error("армия без dwc размещающейся не считается")
	}
}

// Признак анонимной партии игра шлёт то единицей, то строкой, то булевым —
// как и остальные свойства партии. Разбор обязан пережить любой вид и любую
// неожиданность: этим ключом нельзя ронять разбор всего лобби.
func TestGameIsAnonymous(t *testing.T) {
	tests := []struct {
		name string
		json string
		want bool
	}{
		{"единица числом", `{"gameID":"1","anonymousRound":1}`, true},
		{"единица строкой", `{"gameID":"1","anonymousRound":"1"}`, true},
		{"булево", `{"gameID":"1","anonymousRound":true}`, true},
		{"ноль", `{"gameID":"1","anonymousRound":0}`, false},
		{"ноль строкой", `{"gameID":"1","anonymousRound":"0"}`, false},
		{"ключа нет вовсе", `{"gameID":"1"}`, false},
		{"null", `{"gameID":"1","anonymousRound":null}`, false},
		// Незнакомое значение означает «нет»: не открыть лишнего важнее.
		{"неожиданное", `{"gameID":"1","anonymousRound":"maybe"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var g Game
			if err := json.Unmarshal([]byte(tt.json), &g); err != nil {
				t.Fatalf("разбор упал: %v", err)
			}
			if got := g.IsAnonymous(); got != tt.want {
				t.Errorf("анонимная = %v, ожидалось %v", got, tt.want)
			}
		})
	}
}

// lastLogin — миллисекунды настоящего времени; ноль у живого игрока —
// «игра признала неактивным», у бота — просто бот.
func TestPlayerLastLogin(t *testing.T) {
	body := `{"states":{
	  "1":{"players":{
	    "1":{"playerID":1,"nationName":"A","siteUserID":5,"lastLogin":1789000000000},
	    "2":{"playerID":2,"nationName":"B","siteUserID":6,"lastLogin":0},
	    "3":{"playerID":3,"nationName":"C","computerPlayer":true,"lastLogin":0},
	    "4":{"playerID":4,"nationName":"D","siteUserID":7}
	  }},
	  "3":{"map":{"locations":[{"@c":"p","id":1,"n":"x","o":1}]}}
	}}`
	var resp gameStateResponse
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatal(err)
	}
	g, err := resp.build("1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := g.Players[1].LastLogin; !got.Equal(time.UnixMilli(1789000000000)) || g.Players[1].Inactive {
		t.Errorf("A: %+v", g.Players[1])
	}
	if !g.Players[2].Inactive || !g.Players[2].LastLogin.IsZero() {
		t.Errorf("B должен быть неактивным: %+v", g.Players[2])
	}
	if g.Players[3].Inactive {
		t.Errorf("бот не бывает неактивным: %+v", g.Players[3])
	}
	if g.Players[4].Inactive || !g.Players[4].LastLogin.IsZero() {
		t.Errorf("без поля — не знаем: %+v", g.Players[4])
	}
}

// Единица — не время, а метка «активен»: так игра отдаёт всех, кроме нас
// самих (снято с живых партий 15.10.2026). Принять её за время значило бы
// вход в 1970-м. И неактивные рядом с ними остаются неактивными: ноль
// у нескольких при единицах у остальных — это ответ игры, а не молчание.
func TestPlayerLastLoginHidden(t *testing.T) {
	body := `{"states":{
	  "1":{"players":{
	    "1":{"playerID":1,"siteUserID":5,"lastLogin":1},
	    "2":{"playerID":2,"siteUserID":6,"lastLogin":0},
	    "3":{"playerID":3,"computerPlayer":true,"lastLogin":1}
	  }},
	  "3":{"map":{"locations":[{"@c":"p","id":1,"n":"x","o":1}]}}
	}}`
	var resp gameStateResponse
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatal(err)
	}
	g, err := resp.build("1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if p := g.Players[1]; !p.Active || !p.LastLogin.IsZero() || p.Inactive {
		t.Errorf("единица должна значить «активен» без времени: %+v", p)
	}
	if !g.Players[2].Inactive {
		t.Errorf("ноль рядом с единицами — неактивен: %+v", g.Players[2])
	}
	if g.Players[3].Active {
		t.Errorf("бот не бывает «активным»: %+v", g.Players[3])
	}
}

// Ноль у всех разом — игра не сказала, а не все бросили партию.
func TestPlayerLastLoginAllZero(t *testing.T) {
	body := `{"states":{
	  "1":{"players":{
	    "1":{"playerID":1,"siteUserID":5,"lastLogin":0},
	    "2":{"playerID":2,"siteUserID":6,"lastLogin":0}
	  }},
	  "3":{"map":{"locations":[{"@c":"p","id":1,"n":"x","o":1}]}}
	}}`
	var resp gameStateResponse
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatal(err)
	}
	g, err := resp.build("1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if g.Players[1].Inactive || g.Players[2].Inactive {
		t.Errorf("никого нельзя помечать неактивным: %+v", g.Players)
	}
}
