package supremacy

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"Vendetta_admin/internal/domain"
)

// stubMapTypes — счётчики в памяти. Незнакомый тип начинает с нуля.
type stubMapTypes struct {
	ids   map[domain.MapTypeKey]int64
	types map[int64]*domain.MapType
}

// notices — счётчики, где у названных типов (скорость x1) стоит n.
func notices(n int, titles ...string) *stubMapTypes {
	s := &stubMapTypes{ids: map[domain.MapTypeKey]int64{}, types: map[int64]*domain.MapType{}}
	for _, title := range titles {
		s.set(title, n)
	}
	return s
}

func (s *stubMapTypes) get(key domain.MapTypeKey) *domain.MapType {
	id, ok := s.ids[key]
	if !ok {
		id = int64(len(s.ids) + 1)
		s.ids[key] = id
		s.types[id] = &domain.MapType{ID: id, MapTypeKey: key}
	}
	return s.types[id]
}

func (s *stubMapTypes) set(title string, n int) {
	s.get(domain.MapTypeKey{Title: title, Speed: 1}).Remaining = n
}

func (s *stubMapTypes) left(title string) int {
	return s.get(domain.MapTypeKey{Title: title, Speed: 1}).Remaining
}

func (s *stubMapTypes) Sync(_ context.Context, types []domain.MapType, _ time.Time) ([]domain.MapType, error) {
	var out []domain.MapType
	for _, t := range types {
		out = append(out, *s.get(t.MapTypeKey))
	}
	return out, nil
}

func (s *stubMapTypes) Spend(_ context.Context, id int64) (int, error) {
	s.types[id].Remaining--
	return s.types[id].Remaining, nil
}

// Счётчик с нуля молчит, после сохранения считает только новые партии
// и на нуле замолкает снова.
func TestWatcherSpendsNotices(t *testing.T) {
	const title = "The Great War"
	game := func(id string) Game { return Game{GameID: id, Title: title} }
	fast := Game{GameID: "speed", Title: title, TimeScale: 0.25}
	tutorial := Game{GameID: "tutorial", Title: "[Tutorial] - " + title}

	lister := &stubLister{pages: [][]Game{
		{game("old")},
		{game("old"), game("a"), fast, tutorial},
		{game("old"), game("a"), game("b"), game("c")},
		{game("c"), game("d")},
	}}
	types := notices(0)
	notifier := &collectNotifier{}
	lobby := &LobbySnapshot{}
	w := NewWatcher(lister, time.Minute, discardLogger(), notifier, nil, types)
	w.Publish(lobby)

	poll := func(want ...string) {
		t.Helper()
		if err := w.poll(context.Background()); err != nil {
			t.Fatalf("poll: %v", err)
		}
		if !slices.Equal(notifier.got, want) {
			t.Fatalf("сообщили о %v, ожидалось %v", notifier.got, want)
		}
	}
	poll()
	types.set(title, 2)
	poll("a")
	if games, at := lobby.Games(); len(games) != 3 || at.IsZero() {
		t.Errorf("в снимке %d партий на %v, ожидалось 3 без обучающей", len(games), at)
	}
	poll("a", "b")
	if left := types.left(title); left != 0 {
		t.Errorf("осталось %d, ожидался 0", left)
	}
	// Партия c появилась на исчерпанном счётчике — новый её не касается.
	types.set(title, 5)
	poll("a", "b", "d")
}

// Партия, что висит в лобби дольше срока памяти, остаётся знакомой.
func TestWatcherKeepsLongLivedGames(t *testing.T) {
	g := Game{GameID: "111", Title: "The Great War"}
	notifier := &collectNotifier{}
	w := NewWatcher(&stubLister{pages: [][]Game{{g}, {g}, {g}}}, time.Minute, discardLogger(),
		notifier, nil, notices(5, "The Great War"))
	now := time.Now()
	w.now = func() time.Time { return now }
	for range 3 {
		if err := w.poll(context.Background()); err != nil {
			t.Fatal(err)
		}
		now = now.Add(seenRetention + time.Hour)
	}
	if len(notifier.got) != 1 {
		t.Errorf("сообщили %d раз, ожидался 1", len(notifier.got))
	}
}

func TestGameMapType(t *testing.T) {
	for _, tt := range []struct {
		g    Game
		want domain.MapTypeKey
	}{
		{Game{Title: " The Great War "}, domain.MapTypeKey{Title: "The Great War", Speed: 1}},
		{Game{Title: "[Speed] - The Great War", TimeScale: 0.25}, domain.MapTypeKey{Title: "[Speed] - The Great War", Speed: 4}},
		{Game{Title: "Game of LilDark"}, domain.MapTypeKey{Title: "Game of …", Speed: 1}},
		{Game{Title: "Game of Janiproo12"}, domain.MapTypeKey{Title: "Game of …", Speed: 1}},
	} {
		if got := tt.g.MapType(); got != tt.want {
			t.Errorf("%q: %+v, ожидалось %+v", tt.g.Title, got, tt.want)
		}
	}
}

func TestMergeLobbies(t *testing.T) {
	down := errors.New("лежит")
	fetch := func(_ context.Context, lang string) ([]Game, error) {
		switch lang {
		case "ru":
			return []Game{{GameID: "1"}, {GameID: "2"}}, nil
		case "en":
			return []Game{{GameID: "2"}, {GameID: "3"}}, nil
		}
		return nil, down
	}
	games, err := mergeLobbies(context.Background(), []string{"ru", "en", "xx"}, fetch)
	var partial *LobbyPartial
	if !errors.As(err, &partial) || partial.Failed["xx"] == nil {
		t.Errorf("отказ раздела потерялся: %v", err)
	}
	if len(games) != 3 || games[1].LobbyLang() != "ru" || games[2].LobbyLang() != "en" {
		t.Errorf("партии: %+v", games)
	}
	if _, err := mergeLobbies(context.Background(), []string{"xx", "yy"}, fetch); err == nil || errors.As(err, &partial) {
		t.Errorf("не ответил никто, а ошибка %v", err)
	}
}

// Лобби только что добавленного языка запоминается молча, а новые партии
// в нём считаются как обычно.
func TestWatcherNewLanguageStartsQuietly(t *testing.T) {
	const title = "The Great War"
	in := func(id, lang string) Game { return Game{GameID: id, Title: title, lobby: lang} }
	langs := []string{"ru"}
	notifier := &collectNotifier{}
	w := NewWatcher(&stubLister{pages: [][]Game{
		{in("r1", "ru")},
		{in("r1", "ru"), in("r2", "ru"), in("e1", "en"), in("e2", "en")},
		{in("e1", "en"), in("e3", "en")},
	}}, time.Minute, discardLogger(), notifier, nil, notices(9, title))
	w.Langs(func(context.Context) []string { return langs })
	for i, want := range [][]string{{"r1"}, {"r1", "r2"}, {"r1", "r2", "e3"}} {
		if i == 1 {
			langs = []string{"ru", "en"}
		}
		if err := w.poll(context.Background()); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(notifier.got, want) {
			t.Fatalf("опрос %d: сообщили о %v, ожидалось %v", i+1, notifier.got, want)
		}
	}
}

// Партия игрока относится к карте, на которой открыта, на любом языке.
func TestMapTypeByScenario(t *testing.T) {
	for _, tt := range []struct{ title, scenario, want string }{
		{"Spiel von LilDark", "52", "The Great War"},
		{"Game of LilDark", "13243", "Shattered America"},
		{"Game of LilDark", "999999", "Game of …"},
		{"New Map", "999999", "New Map"},
	} {
		if got := (Game{Title: tt.title, ScenarioID: tt.scenario}).MapType(); got.Title != tt.want || got.Speed != 1 {
			t.Errorf("%q (%s): %+v, ожидалось %q", tt.title, tt.scenario, got, tt.want)
		}
	}
}
