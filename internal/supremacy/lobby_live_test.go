//go:build live

package supremacy

import (
	"context"
	"log/slog"
	"maps"
	"os"
	"slices"
	"testing"
	"time"

	"Vendetta_admin/internal/domain"
)

// Живая проверка лобби: какие языковые разделы непустые, какие в них типы
// карт и один ли scenarioID у одинаковых. В партии не заходит.
//
//	set -a; . ./.env; set +a
//	go test -tags live -run TestLobbyLive -v ./internal/supremacy/
func TestLobbyLive(t *testing.T) {
	c := NewClient(os.Getenv("S1914_USER"), os.Getenv("S1914_PASSWORD"), os.Getenv("S1914_LANG"),
		slog.New(slog.NewTextHandler(os.Stderr, nil)))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	seen := map[string]bool{}
	types := map[domain.MapTypeKey]int{}
	scenarios := map[domain.MapTypeKey]map[string]int{}
	for i, l := range domain.LobbyLangs {
		if i > 0 {
			time.Sleep(time.Second)
		}
		games, err := c.openGamesIn(ctx, l.Code)
		if err != nil {
			t.Errorf("раздел %s: %v", l.Code, err)
			if i == 0 {
				t.FailNow() // не пустили — дальше не ломимся
			}
			continue
		}
		fresh, langs := 0, map[string]int{}
		for _, g := range games {
			langs[g.Language]++
			if seen[g.GameID] {
				continue
			}
			seen[g.GameID] = true
			fresh++
			key := g.MapType()
			if title, ok := domain.CatalogTitle(g.ScenarioID); !ok || title != g.Title {
				t.Logf("  сценарий %s (в справочнике %v): %q -> %q x%d", g.ScenarioID, ok, g.Title, key.Title, key.Speed)
			}
			if !skipped(g.Title) && !slices.ContainsFunc(domain.CatalogTypes(), func(m domain.MapType) bool { return m.MapTypeKey == key }) {
				t.Logf("  НЕТ В СПИСКЕ: %+v сценарий %s", key, g.ScenarioID)
			}
			types[key]++
			if scenarios[key] == nil {
				scenarios[key] = map[string]int{}
			}
			scenarios[key][g.ScenarioID]++
		}
		t.Logf("раздел %s: партий %d, новых к прежним %d, language=%v", l.Code, len(games), fresh, langs)
	}
	for _, k := range slices.SortedFunc(maps.Keys(types), func(a, b domain.MapTypeKey) int { return types[b] - types[a] }) {
		t.Logf("%3d  x%-2d %-45q scenarioID=%v", types[k], k.Speed, k.Title, scenarios[k])
	}
}
