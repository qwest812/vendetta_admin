package domain

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// TelegramChat — куда бот пишет: чат и, у групп с темами, тема.
type TelegramChat struct {
	// ID — число (у групп и каналов отрицательное) либо «@имя» публичного чата.
	ID    string
	Topic int
}

// String — запись, которую понимает ParseTelegramChat: «-1001234567890/5».
func (c TelegramChat) String() string {
	if c.Topic > 0 {
		return c.ID + "/" + strconv.Itoa(c.Topic)
	}
	return c.ID
}

var (
	// ErrTelegramChat — не похоже ни на номер, ни на имя, ни на ссылку.
	ErrTelegramChat = errors.New("не похоже на чат телеграма")
	// ErrTelegramInvite — ссылка-приглашение: номера чата в ней нет.
	ErrTelegramInvite = errors.New("ссылка-приглашение не говорит, какой это чат")

	tgNumber = regexp.MustCompile(`^(-?[0-9]{1,20})(?:[/_]([0-9]{1,10}))?$`)
	tgName   = regexp.MustCompile(`^@?([A-Za-z][A-Za-z0-9_]{3,31})$`)
	tgDigits = regexp.MustCompile(`^[0-9]{1,20}$`)
)

// ParseTelegramChat понимает номер чата, «@имя» и ссылки: на сообщение
// (t.me/c/123/15, t.me/name/15), на сообщение темы (t.me/c/123/5/15)
// и адрес чата в веб-версии (web.telegram.org/a/#-100123).
func ParseTelegramChat(s string) (TelegramChat, error) {
	s = strings.TrimSpace(s)
	if m := tgNumber.FindStringSubmatch(s); m != nil {
		return tgChat(m[1], m[2])
	}
	if strings.HasPrefix(s, "@") {
		name, topic, _ := strings.Cut(s, "/")
		return tgByName(name, topic)
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return TelegramChat{}, ErrTelegramChat
	}
	switch strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") {
	case "web.telegram.org":
		at, _, _ := strings.Cut(u.Fragment, "?")
		if m := tgNumber.FindStringSubmatch(at); m != nil {
			return tgChat(m[1], m[2])
		}
		return tgByName(at, "")
	case "t.me", "telegram.me", "telegram.dog":
	default:
		return TelegramChat{}, ErrTelegramChat
	}

	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if parts[0] == "s" && len(parts) > 1 { // t.me/s/name — просмотр канала
		parts = parts[1:]
	}
	if strings.HasPrefix(parts[0], "+") || parts[0] == "joinchat" {
		return TelegramChat{}, ErrTelegramInvite
	}
	private := parts[0] == "c"
	if private {
		parts = parts[1:]
	}
	if len(parts) == 0 {
		return TelegramChat{}, ErrTelegramChat
	}
	// Одно число после чата — сообщение, два — тема и сообщение.
	topic := u.Query().Get("thread")
	if topic == "" && len(parts) >= 3 {
		topic = parts[1]
	}
	if private {
		if !tgDigits.MatchString(parts[0]) {
			return TelegramChat{}, ErrTelegramChat
		}
		return tgChat("-100"+parts[0], topic)
	}
	return tgByName(parts[0], topic)
}

func tgByName(name, topic string) (TelegramChat, error) {
	m := tgName.FindStringSubmatch(name)
	if m == nil {
		return TelegramChat{}, ErrTelegramChat
	}
	return tgChat("@"+m[1], topic)
}

func tgChat(id, topic string) (TelegramChat, error) {
	if strings.Trim(id, "-0") == "" {
		return TelegramChat{}, ErrTelegramChat
	}
	c := TelegramChat{ID: id}
	if topic != "" {
		n, err := strconv.Atoi(topic)
		if err != nil || n < 0 {
			return TelegramChat{}, ErrTelegramChat
		}
		// Тема 1 — «General»: писать в неё телеграм велит без номера темы.
		if n > 1 {
			c.Topic = n
		}
	}
	return c, nil
}

// Supergroup — тот же номер в записи супергруппы. Веб-версия /k/ показывает
// его без «-100», и отличить такой номер от обычной группы по виду нельзя.
func (c TelegramChat) Supergroup() (TelegramChat, bool) {
	digits := strings.TrimPrefix(c.ID, "-")
	if strings.HasPrefix(c.ID, "-100") || !tgDigits.MatchString(digits) {
		return c, false
	}
	return TelegramChat{ID: "-100" + digits, Topic: c.Topic}, true
}

// TelegramChatInfo — чат, который бот видел сам.
type TelegramChatInfo struct {
	ID    string
	Title string
}
