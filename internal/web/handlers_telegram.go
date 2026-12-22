package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"Vendetta_admin/internal/domain"
	"Vendetta_admin/internal/supremacy"
)

// Чат для уведомлений — в «Настройках», только руту. Сам токен бота живёт
// в .env: через страницу он не проходит.

// telegramTimeout — сколько ждать телеграм, пока человек смотрит на кнопку.
const telegramTimeout = 25 * time.Second

// telegramBot — что странице нужно от бота.
type telegramBot interface {
	Chat(ctx context.Context) (domain.TelegramChat, error)
	SendTest(ctx context.Context, chat domain.TelegramChat, text string) (domain.TelegramChat, error)
	FindChats(ctx context.Context) ([]domain.TelegramChatInfo, error)
}

// telegramState — готов ли бот писать: «token» — нет токена, «chat» —
// не выбран чат, пусто — готов.
func (s *Server) telegramState(ctx context.Context) string {
	if s.telegram == nil {
		return "token"
	}
	chat, err := s.telegram.Chat(ctx)
	if err != nil {
		s.log.Error("чат телеграма", "err", err)
		return ""
	}
	if chat.ID == "" {
		return "chat"
	}
	return ""
}

// telegramView — карточка чата.
type telegramView struct {
	NoToken bool
	// Input — что стоит в поле: нынешний чат или то, что не подошло.
	Input string
	Chat  domain.TelegramChat
	Err   string
	Saved bool
	// Reset — поле очистили: действует чат из .env, проверки не было.
	Reset bool
	// Searched — искали ли чаты; Found — что нашли.
	Searched bool
	Found    []domain.TelegramChatInfo
}

func (s *Server) telegramCard(ctx context.Context) (telegramView, error) {
	if s.telegram == nil {
		return telegramView{NoToken: true}, nil
	}
	chat, err := s.telegram.Chat(ctx)
	return telegramView{Chat: chat, Input: chat.String()}, err
}

// telegramSet меняет чат. Сначала пишет туда проверочное сообщение: чат,
// куда бот писать не может, не сохраняется, и прежний продолжает работать.
func (s *Server) telegramSet(w http.ResponseWriter, r *http.Request) {
	if s.telegram == nil || s.settings == nil {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), telegramTimeout)
	defer cancel()

	input := strings.TrimSpace(r.PostFormValue("chat"))
	lang := langOf(r)
	fail := func(msg string) {
		view, err := s.telegramCard(ctx)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		view.Input, view.Err = input, msg
		s.telegramRender(w, r, view)
	}

	var chat domain.TelegramChat
	if input != "" { // пустое поле — вернуться к чату из .env
		var err error
		chat, err = domain.ParseTelegramChat(input)
		switch {
		case errors.Is(err, domain.ErrTelegramInvite):
			fail(lang.T("telegram.invite"))
			return
		case err != nil:
			fail(lang.T("telegram.bad"))
			return
		}
		chat, err = s.telegram.SendTest(ctx, chat, lang.T("telegram.test"))
		if errors.Is(err, supremacy.ErrChatNotFound) {
			fail(lang.T("telegram.notfound"))
			return
		}
		if err != nil {
			fail(lang.T("telegram.failed", err))
			return
		}
	}
	if err := s.settings.SetTelegramChat(r.Context(), chat, currentUser(r).ID); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.logAuditOn(r, "telegram_chat", "settings", 0, map[string]any{"chat": chat.String()})

	view, err := s.telegramCard(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	view.Saved, view.Reset = input != "", input == ""
	s.telegramRender(w, r, view)
}

// telegramFind показывает чаты, где бота недавно видели: для закрытой
// группы это самый короткий путь.
func (s *Server) telegramFind(w http.ResponseWriter, r *http.Request) {
	if s.telegram == nil {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), telegramTimeout)
	defer cancel()
	view, err := s.telegramCard(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	view.Searched = true
	if view.Found, err = s.telegram.FindChats(ctx); err != nil {
		view.Searched, view.Err = false, langOf(r).T("telegram.failed", err)
	}
	s.telegramRender(w, r, view)
}

func (s *Server) telegramRender(w http.ResponseWriter, r *http.Request, view telegramView) {
	s.renderPartial(w, r, "settings", "telegram-card", map[string]any{"T": view})
}
