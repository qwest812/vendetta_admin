package web

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"Vendetta_admin/internal/domain"
	"Vendetta_admin/internal/i18n"
)

type stubBot struct {
	chat domain.TelegramChat
	err  error
}

func (b stubBot) Chat(context.Context) (domain.TelegramChat, error) { return b.chat, b.err }
func (b stubBot) SendTest(_ context.Context, c domain.TelegramChat, _ string) (domain.TelegramChat, error) {
	return c, nil
}
func (b stubBot) FindChats(context.Context) ([]domain.TelegramChatInfo, error) { return nil, nil }

func TestTelegramState(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	for want, s := range map[string]*Server{
		"token": {log: log},
		"chat":  {log: log, telegram: stubBot{}},
		"":      {log: log, telegram: stubBot{chat: domain.TelegramChat{ID: "-1"}}},
	} {
		if got := s.telegramState(context.Background()); got != want {
			t.Errorf("состояние %q, ожидалось %q", got, want)
		}
	}
	// База не ответила — это не «чат не выбран».
	if got := (&Server{log: log, telegram: stubBot{err: errors.New("x")}}).telegramState(context.Background()); got != "" {
		t.Errorf("при отказе базы: %q", got)
	}
}

func TestTelegramCard(t *testing.T) {
	tmpls, err := parseSite()
	if err != nil {
		t.Fatal(err)
	}
	chat := domain.TelegramChat{ID: "-1001", Topic: 5}
	for name, tt := range map[string]struct {
		view telegramView
		want []string
		deny string
	}{
		"нет токена": {telegramView{NoToken: true}, []string{"TELEGRAM_BOT_TOKEN"}, "<form"},
		"сохранено":  {telegramView{Chat: chat, Input: chat.String(), Saved: true}, []string{`value="-1001/5"`, "в чат -1001/5"}, "class=\"error\""},
		"сброс":      {telegramView{Chat: chat, Reset: true}, []string{"из .env: -1001/5"}, "Проверочное сообщение уже"},
		"отказ":      {telegramView{Input: "чушь", Err: "Не похоже"}, []string{`value="чушь"`, "Не похоже"}, "Готово"},
		"найдено": {telegramView{Searched: true, Found: []domain.TelegramChatInfo{{ID: "-7", Title: "<b>Клан</b>"}}},
			[]string{`name="chat" value="-7"`, "&lt;b&gt;Клан"}, "нигде не видели"},
		"пусто": {telegramView{Searched: true}, []string{"нигде не видели"}, "Выбрать"},
	} {
		var buf bytes.Buffer
		if err := tmpls[i18n.RU]["settings"].ExecuteTemplate(&buf, "telegram-card", map[string]any{"T": tt.view, "CSRFToken": "x"}); err != nil {
			t.Fatal(err)
		}
		for _, w := range tt.want {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: нет %q", name, w)
			}
		}
		if strings.Contains(buf.String(), tt.deny) {
			t.Errorf("%s: лишнее %q", name, tt.deny)
		}
	}
}
