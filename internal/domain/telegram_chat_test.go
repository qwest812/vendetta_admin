package domain

import (
	"errors"
	"testing"
)

func TestParseTelegramChat(t *testing.T) {
	for in, want := range map[string]TelegramChat{
		"-1001234567890":                                {ID: "-1001234567890"},
		" -4012345678 ":                                 {ID: "-4012345678"},
		"-1001234567890/5":                              {ID: "-1001234567890", Topic: 5},
		"-1001234567890/1":                              {ID: "-1001234567890"},
		"@my_group":                                     {ID: "@my_group"},
		"https://t.me/c/1234567890/15":                  {ID: "-1001234567890"},
		"t.me/c/1234567890/5/15":                        {ID: "-1001234567890", Topic: 5},
		"https://t.me/c/1234567890/15?thread=7":         {ID: "-1001234567890", Topic: 7},
		"https://t.me/my_group":                         {ID: "@my_group"},
		"https://t.me/my_group/15":                      {ID: "@my_group"},
		"https://t.me/my_group/5/15":                    {ID: "@my_group", Topic: 5},
		"https://t.me/s/my_channel":                     {ID: "@my_channel"},
		"https://web.telegram.org/a/#-1001234567890":    {ID: "-1001234567890"},
		"https://web.telegram.org/a/#-1001234567890_12": {ID: "-1001234567890", Topic: 12},
		"https://web.telegram.org/k/#@my_group":         {ID: "@my_group"},
	} {
		got, err := ParseTelegramChat(in)
		if err != nil || got != want {
			t.Errorf("%q: %+v %v, ожидалось %+v", in, got, err, want)
			continue
		}
		// Записанное в базу читается тем же разбором.
		if back, err := ParseTelegramChat(got.String()); err != nil || back != got {
			t.Errorf("%q: после записи %+v %v", in, back, err)
		}
	}
	for _, in := range []string{"https://t.me/+AbCdEf123", "t.me/joinchat/AbCdEf"} {
		if _, err := ParseTelegramChat(in); !errors.Is(err, ErrTelegramInvite) {
			t.Errorf("%q: %v", in, err)
		}
	}
	for _, in := range []string{"", "0", "моя группа", "https://example.com/c/1/2", "@my_group/abc", "https://t.me/", "t.me/c", "t.me/c/abc/1", "https://web.telegram.org/a/"} {
		if got, err := ParseTelegramChat(in); !errors.Is(err, ErrTelegramChat) {
			t.Errorf("%q: %+v %v", in, got, err)
		}
	}
}

func TestTelegramSupergroup(t *testing.T) {
	for in, want := range map[string]string{"-1234567890": "-1001234567890", "1234567890": "-1001234567890",
		"-1001234567890": "", "@my_group": ""} {
		got, ok := (TelegramChat{ID: in}).Supergroup()
		if ok != (want != "") || (ok && got.ID != want) {
			t.Errorf("%q: %q %v", in, got.ID, ok)
		}
	}
}
