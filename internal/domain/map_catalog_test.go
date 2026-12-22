package domain

import "testing"

func TestMapCatalog(t *testing.T) {
	ids := map[string]bool{}
	for _, s := range MapCatalog {
		if s.ID == "" || s.Title == "" || s.Speed < 1 || ids[s.ID] {
			t.Errorf("негодная строка справочника: %+v", s)
		}
		ids[s.ID] = true
	}
	// Повтор в одном INSERT — лишняя строка, а в Sync и вовсе ошибка базы.
	keys := map[MapTypeKey]bool{}
	for _, m := range CatalogTypes() {
		if keys[m.MapTypeKey] {
			t.Errorf("тип повторяется: %+v", m.MapTypeKey)
		}
		keys[m.MapTypeKey] = true
	}
	for _, k := range []MapTypeKey{{"The Great War", 1}, {"[Speed] - The Great War", 4}, {"Shattered America", 1}} {
		if !keys[k] {
			t.Errorf("нет карты %+v", k)
		}
	}
}
