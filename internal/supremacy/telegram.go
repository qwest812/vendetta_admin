package supremacy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"Vendetta_admin/internal/domain"
)

const telegramAPI = "https://api.telegram.org"

// TelegramNotifier рассказывает о найденных играх в чат телеграма.
//
// Ретраев внутри нет намеренно: воркер не помечает игру увиденной, если
// уведомление не ушло, так что повтор случится сам на следующем тике.
type TelegramNotifier struct {
	http   *http.Client
	base   string // адрес API; в тестах подменяется на httptest
	token  string
	chat   func(context.Context) (domain.TelegramChat, error)
	userID func() string
}

// errNoChat — бот есть, а писать ему некуда.
var errNoChat = errors.New("телеграм: чат не выбран")

// NewTelegramNotifier готовит отправителя. chat спрашивается перед каждым
// сообщением: рут меняет чат в «Настройках», и перезапуск для этого не нужен.
//
// Тема нужна только для групп-форумов; ноль означает «обычный чат» — тогда
// поле в запрос не попадает вовсе, иначе телеграм ответит, что темы тут нет.
//
// userID отдаёт аккаунт для ссылки. Это функция, а не строка, потому что
// отправитель создаётся до логина в игру, а userID известен только после.
// nil допустим — ссылка тогда будет без uid.
func NewTelegramNotifier(token string, chat func(context.Context) (domain.TelegramChat, error), userID func() string) *TelegramNotifier {
	if userID == nil {
		userID = func() string { return "" }
	}
	return &TelegramNotifier{
		http:   &http.Client{Timeout: 15 * time.Second},
		base:   telegramAPI,
		token:  token,
		chat:   chat,
		userID: userID,
	}
}

func (t *TelegramNotifier) Notify(ctx context.Context, g Game) error {
	return t.send(ctx, telegramText(g, PlayURL(t.userID())))
}

// NotifyHunt сообщает, что искомый игрок нашёлся в открытой партии.
func (t *TelegramNotifier) NotifyHunt(ctx context.Context, hit domain.HuntHit, g Game) error {
	return t.send(ctx, huntText(hit, g, PlayURL(t.userID())))
}

// Chat — куда бот пишет сейчас. Пустой ID — чат не выбран.
func (t *TelegramNotifier) Chat(ctx context.Context) (domain.TelegramChat, error) { return t.chat(ctx) }

// SendTest проверяет чат настоящим сообщением: иначе не узнать, добавлен ли
// туда бот и дают ли ему писать. Возвращает чат, который подошёл: номер без
// «-100» пробуется и как супергруппа.
func (t *TelegramNotifier) SendTest(ctx context.Context, chat domain.TelegramChat, text string) (domain.TelegramChat, error) {
	err := t.sendTo(ctx, chat, escapeHTML(text))
	if super, ok := chat.Supergroup(); ok && errors.Is(err, ErrChatNotFound) {
		if t.sendTo(ctx, super, escapeHTML(text)) == nil {
			return super, nil
		}
	}
	return chat, err
}

// FindChats — чаты, где бота недавно добавили или что-то ему написали.
// Телеграм помнит такое сутки, а полного списка чатов боту не отдаёт.
func (t *TelegramNotifier) FindChats(ctx context.Context) ([]domain.TelegramChatInfo, error) {
	raw, err := t.call(ctx, "getUpdates", map[string]any{"limit": 100, "timeout": 0})
	if err != nil {
		return nil, err
	}
	type holder struct {
		Chat struct {
			ID        int64  `json:"id"`
			Title     string `json:"title"`
			FirstName string `json:"first_name"`
			Username  string `json:"username"`
		} `json:"chat"`
	}
	var updates []struct {
		Message *holder `json:"message"`
		Post    *holder `json:"channel_post"`
		Member  *holder `json:"my_chat_member"`
	}
	if err := json.Unmarshal(raw, &updates); err != nil {
		return nil, fmt.Errorf("телеграм: разбор обновлений: %w", err)
	}
	var out []domain.TelegramChatInfo
	seen := map[int64]bool{}
	// С конца: свежие чаты нужнее.
	for i := len(updates) - 1; i >= 0; i-- {
		for _, h := range []*holder{updates[i].Message, updates[i].Post, updates[i].Member} {
			if h == nil || h.Chat.ID == 0 || seen[h.Chat.ID] {
				continue
			}
			seen[h.Chat.ID] = true
			title := h.Chat.Title
			if title == "" {
				title = h.Chat.FirstName
			}
			if title == "" {
				title = h.Chat.Username
			}
			out = append(out, domain.TelegramChatInfo{ID: strconv.FormatInt(h.Chat.ID, 10), Title: title})
		}
	}
	return out, nil
}

// send отправляет готовый текст в выбранный чат.
func (t *TelegramNotifier) send(ctx context.Context, text string) error {
	chat, err := t.chat(ctx)
	if err != nil {
		return fmt.Errorf("телеграм: какой чат: %w", err)
	}
	if chat.ID == "" {
		return errNoChat
	}
	return t.sendTo(ctx, chat, text)
}

// ErrChatNotFound — телеграм не знает такого чата или бота в нём нет.
var ErrChatNotFound = errors.New("chat not found")

func (t *TelegramNotifier) sendTo(ctx context.Context, chat domain.TelegramChat, text string) error {
	msg := map[string]any{
		"chat_id":    chat.ID,
		"text":       text,
		"parse_mode": "HTML",
		// Превью ни к чему: по ссылке незалогиненному покажут страницу входа.
		"link_preview_options": map[string]bool{"is_disabled": true},
	}
	if chat.Topic != 0 {
		msg["message_thread_id"] = chat.Topic
	}
	_, err := t.call(ctx, "sendMessage", msg)
	return err
}

// call зовёт метод API и отдаёт его result.
func (t *TelegramNotifier) call(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	payload, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		t.base+"/bot"+t.token+"/"+method, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("телеграм: %w", hideToken(err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("телеграм: %w", hideToken(err))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("телеграм: чтение ответа: %w", hideToken(err))
	}

	// Отказ телеграм тоже отдаёт JSON'ом, а вот на 5xx может прийти HTML.
	var res struct {
		OK          bool            `json:"ok"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("телеграм: http %d, ответ не разобрался как JSON", resp.StatusCode)
	}
	if !res.OK {
		if strings.Contains(strings.ToLower(res.Description), ErrChatNotFound.Error()) {
			return nil, fmt.Errorf("телеграм: error_code=%d %w", res.ErrorCode, ErrChatNotFound)
		}
		return nil, fmt.Errorf("телеграм: error_code=%d %s", res.ErrorCode, res.Description)
	}
	return res.Result, nil
}

// telegramText собирает сообщение. Разметка — HTML, а не MarkdownV2: в
// названиях игр сплошь скобки и дефисы, которые в MarkdownV2 пришлось бы
// экранировать поштучно.
func telegramText(g Game, link string) string {
	var b strings.Builder
	b.WriteString("🎮 <b>")
	b.WriteString(escapeHTML(g.Title))
	b.WriteString("</b>" + speedMark(g) + "\n")

	// Числа игра отдаёт строками и на некоторых играх часть полей пустая —
	// показываем только то, что реально пришло.
	var parts []string
	if g.OpenSlots != "" {
		parts = append(parts, "свободно "+escapeHTML(g.OpenSlots))
	}
	if g.NrOfPlayers != "" {
		parts = append(parts, "игроков "+escapeHTML(g.NrOfPlayers))
	}
	if g.DayOfGame != "" {
		parts = append(parts, "день "+escapeHTML(g.DayOfGame))
	}
	if len(parts) > 0 {
		b.WriteString(strings.Join(parts, " · "))
		b.WriteByte('\n')
	}

	// Ссылка ведёт в игру вообще, а не в найденную партию, поэтому id рядом
	// обязателен: по нему её отыскивают в списке.
	fmt.Fprintf(&b, `<a href="%s">открыть</a> · id %s`, escapeHTML(link), escapeHTML(g.GameID))
	return b.String()
}

// huntText — сообщение о найденном игроке: кто, в какой партии и за какую
// страну. Строка с цифрами партии та же, что у найденной игры.
func huntText(hit domain.HuntHit, g Game, link string) string {
	var b strings.Builder
	b.WriteString("🔎 <b>")
	b.WriteString(escapeHTML(hit.Nickname))
	b.WriteString("</b> в партии <b>")
	b.WriteString(escapeHTML(g.Title))
	b.WriteString("</b>" + speedMark(g) + "\n")

	var parts []string
	if hit.Nation != "" {
		parts = append(parts, "за "+escapeHTML(hit.Nation))
	}
	if g.OpenSlots != "" {
		parts = append(parts, "свободно "+escapeHTML(g.OpenSlots))
	}
	if g.NrOfPlayers != "" {
		parts = append(parts, "игроков "+escapeHTML(g.NrOfPlayers))
	}
	if g.DayOfGame != "" {
		parts = append(parts, "день "+escapeHTML(g.DayOfGame))
	}
	if len(parts) > 0 {
		b.WriteString(strings.Join(parts, " · "))
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, `<a href="%s">открыть</a> · id %s`, escapeHTML(link), escapeHTML(g.GameID))
	return b.String()
}

// speedMark — пометка ускоренной партии. У обычной её нет.
func speedMark(g Game) string {
	if speed := g.MapType().Speed; speed > 1 {
		return fmt.Sprintf(" · ⚡ x%d", speed)
	}
	return ""
}

// escapeHTML экранирует то и только то, что требует режим HTML у телеграма.
// html.EscapeString здесь не годится: он превращает кавычки и апострофы в
// числовые сущности, а их телеграм оставляет в тексте как есть.
var escapeHTML = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace

// hideToken убирает из ошибки адрес запроса: в нём токен бота, а ошибка
// уходит в лог.
func hideToken(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		return uerr.Err
	}
	return err
}
