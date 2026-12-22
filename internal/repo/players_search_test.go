package repo

import "testing"

// Подчёркивание и процент в нике — обычные символы, а не шаблон.
func TestLikeEscape(t *testing.T) {
	if got, want := likeEscape(`a_b%c\d`), `a\_b\%c\\d`; got != want {
		t.Errorf("likeEscape = %s, ожидалось %s", got, want)
	}
}
