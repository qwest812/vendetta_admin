package supremacy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"Vendetta_admin/internal/domain"
)

// newTestNotifier подсовывает отправителю локальный сервер вместо телеграма.
func newTestNotifier(srv *httptest.Server) *TelegramNotifier {
	return newTestTopicNotifier(srv, 0)
}

const testUserID = "101408369"

func newTestTopicNotifier(srv *httptest.Server, topicID int) *TelegramNotifier {
	n := NewTelegramNotifier("123:secret", func(context.Context) (domain.TelegramChat, error) {
		return domain.TelegramChat{ID: "-1001", Topic: topicID}, nil
	}, func() string { return testUserID })
	n.base = srv.URL
	n.http = srv.Client()
	return n
}

// catchBody поднимает сервер, который принимает всё подряд и запоминает тело.
func catchBody(t *testing.T, got *map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, got); err != nil {
			t.Errorf("тело запроса не разобралось: %v", err)
		}
		io.WriteString(w, `{"ok":true,"result":{"message_id":1}}`)
	}))
}

// В группе-форуме без message_thread_id сообщение улетит в общую тему.
func TestTelegramNotifySendsToTopic(t *testing.T) {
	var body map[string]any
	srv := catchBody(t, &body)
	defer srv.Close()

	if err := newTestTopicNotifier(srv, 42).Notify(context.Background(), Game{GameID: "1", Title: "X"}); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if body["message_thread_id"] != float64(42) {
		t.Errorf("message_thread_id = %v, ожидалось 42", body["message_thread_id"])
	}
}

// А в обычном чате тем нет, и телеграм отвергает запрос с указанием темы —
// поэтому поля не должно быть вовсе, а не «ноль».
func TestTelegramNotifyOmitsTopicWhenUnset(t *testing.T) {
	var body map[string]any
	srv := catchBody(t, &body)
	defer srv.Close()

	if err := newTestNotifier(srv).Notify(context.Background(), Game{GameID: "1", Title: "X"}); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if _, ok := body["message_thread_id"]; ok {
		t.Errorf("в запрос попала тема, хотя её не задавали: %v", body["message_thread_id"])
	}
}

func TestTelegramNotifySendsMessage(t *testing.T) {
	var gotPath string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Errorf("тело запроса не разобралось: %v", err)
		}
		io.WriteString(w, `{"ok":true,"result":{"message_id":1}}`)
	}))
	defer srv.Close()

	g := Game{GameID: "4123", Title: "The Great War", OpenSlots: "3", NrOfPlayers: "27", DayOfGame: "1"}
	if err := newTestNotifier(srv).Notify(context.Background(), g); err != nil {
		t.Fatalf("Notify: %v", err)
	}

	if want := "/bot123:secret/sendMessage"; gotPath != want {
		t.Errorf("запрос ушёл на %s, ожидалось %s", gotPath, want)
	}
	if gotBody["chat_id"] != "-1001" {
		t.Errorf("chat_id = %v, ожидалось -1001", gotBody["chat_id"])
	}
	if gotBody["parse_mode"] != "HTML" {
		t.Errorf("parse_mode = %v, ожидался HTML", gotBody["parse_mode"])
	}

	text, _ := gotBody["text"].(string)
	// В ссылке ожидаем аккаунт воркера, а id найденной игры — отдельно
	// текстом: по ссылке открывается игра вообще, а не эта партия.
	for _, want := range []string{
		"The Great War", "свободно 3", "игроков 27", "день 1",
		"https://www.supremacy1914.com/game.php?bust=1&amp;uid=" + testUserID, "id 4123",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("в сообщении нет %q:\n%s", want, text)
		}
	}
}

// Отказ телеграма приходит с ok=false и http 200 далеко не всегда — важно,
// что воркер увидит ошибку и повторит на следующем тике.
func TestTelegramNotifyReportsAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`)
	}))
	defer srv.Close()

	err := newTestNotifier(srv).Notify(context.Background(), Game{GameID: "1", Title: "X"})
	if err == nil {
		t.Fatal("ожидалась ошибка, получили nil")
	}
	if !strings.Contains(err.Error(), "chat not found") {
		t.Errorf("в ошибке нет описания от телеграма: %v", err)
	}
}

func TestTelegramNotifyReportsNonJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		io.WriteString(w, "<html>502 Bad Gateway</html>")
	}))
	defer srv.Close()

	err := newTestNotifier(srv).Notify(context.Background(), Game{GameID: "1", Title: "X"})
	if err == nil {
		t.Fatal("ожидалась ошибка, получили nil")
	}
	if !strings.Contains(err.Error(), "502") {
		t.Errorf("в ошибке нет http-статуса: %v", err)
	}
}

// Ошибки уходят в лог, а адрес запроса содержит токен бота — его там быть
// не должно.
func TestTelegramNotifyHidesTokenFromError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Close() // соединиться уже не с кем — получим сетевую ошибку

	err := newTestNotifier(srv).Notify(context.Background(), Game{GameID: "1", Title: "X"})
	if err == nil {
		t.Fatal("ожидалась ошибка, получили nil")
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("токен утёк в текст ошибки: %v", err)
	}
}

// Название игры приходит от других игроков, так что разметку из него надо
// обезвредить — иначе телеграм отклонит сообщение целиком.
func TestTelegramTextEscapesMarkup(t *testing.T) {
	text := telegramText(Game{GameID: "1", Title: `<b>Fake</b> & "co"`}, PlayURL(testUserID))
	if !strings.Contains(text, "&lt;b&gt;Fake&lt;/b&gt; &amp; \"co\"") {
		t.Errorf("разметка в названии не обезврежена:\n%s", text)
	}
}

// Пустые поля игра отдаёт нередко; сообщение не должно превращаться в
// «свободно  · игроков  · день».
func TestTelegramTextSkipsEmptyFields(t *testing.T) {
	text := telegramText(Game{GameID: "7", Title: "Mesopotamia", OpenSlots: "5"}, PlayURL(testUserID))
	if !strings.Contains(text, "свободно 5") {
		t.Errorf("нет числа слотов:\n%s", text)
	}
	for _, unwanted := range []string{"игроков", "день"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("в сообщении оказалось пустое поле %q:\n%s", unwanted, text)
		}
	}
}

// Скорость видна в сообщении: по «Game of …» её не угадать.
func TestTelegramSpeedMark(t *testing.T) {
	fast := telegramText(Game{GameID: "1", Title: "Game of X", TimeScale: 0.25}, PlayURL(testUserID))
	if !strings.Contains(fast, "<b>Game of X</b> · ⚡ x4\n") {
		t.Errorf("нет пометки скорости: %q", fast)
	}
	if plain := telegramText(Game{GameID: "1", Title: "Game of X", TimeScale: 1}, PlayURL(testUserID)); strings.Contains(plain, "⚡") {
		t.Errorf("обычная партия помечена ускоренной: %q", plain)
	}
}

// Чат спрашивается перед каждым сообщением: смена в админке действует сразу.
func TestTelegramChatChangesLive(t *testing.T) {
	var body map[string]any
	srv := catchBody(t, &body)
	defer srv.Close()
	n := newTestNotifier(srv)
	chat := domain.TelegramChat{}
	n.chat = func(context.Context) (domain.TelegramChat, error) { return chat, nil }

	if err := n.Notify(context.Background(), Game{GameID: "1"}); err == nil || body != nil {
		t.Fatalf("без чата: err=%v, тело %v", err, body)
	}
	for _, id := range []string{"-5", "@other"} {
		chat.ID = id
		if err := n.Notify(context.Background(), Game{GameID: "1"}); err != nil || body["chat_id"] != id {
			t.Errorf("чат %q: err=%v, ушло в %v", id, err, body["chat_id"])
		}
	}
}

// Номер из веб-версии /k/ не подошёл — пробуем его же как супергруппу.
func TestTelegramSendTestSupergroup(t *testing.T) {
	var tried []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		id, _ := m["chat_id"].(string)
		tried = append(tried, id)
		if id != "-1001234567890" {
			io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`)
			return
		}
		io.WriteString(w, `{"ok":true,"result":{}}`)
	}))
	defer srv.Close()
	n := newTestNotifier(srv)
	got, err := n.SendTest(context.Background(), domain.TelegramChat{ID: "-1234567890"}, "проверка")
	if err != nil || got.ID != "-1001234567890" || len(tried) != 2 {
		t.Errorf("%+v %v, пробовали %v", got, err, tried)
	}
	if _, err := n.SendTest(context.Background(), domain.TelegramChat{ID: "@nope"}, "x"); !errors.Is(err, ErrChatNotFound) {
		t.Errorf("чужой чат: %v", err)
	}
}

func TestTelegramFindChats(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/getUpdates") {
			t.Errorf("запрос на %s", r.URL.Path)
		}
		io.WriteString(w, `{"ok":true,"result":[
			{"update_id":1,"message":{"chat":{"id":-1001,"title":"Старая"}}},
			{"update_id":2,"my_chat_member":{"chat":{"id":-1002,"title":"Новая"}}},
			{"update_id":3,"message":{"chat":{"id":-1001,"title":"Старая"}}},
			{"update_id":4,"callback_query":{}},
			{"update_id":5,"message":{"chat":{"id":7,"first_name":"Ann"}}}]}`)
	}))
	defer srv.Close()
	got, err := newTestNotifier(srv).FindChats(context.Background())
	want := []domain.TelegramChatInfo{{ID: "7", Title: "Ann"}, {ID: "-1001", Title: "Старая"}, {ID: "-1002", Title: "Новая"}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%+v %v", got, err)
	}
}
