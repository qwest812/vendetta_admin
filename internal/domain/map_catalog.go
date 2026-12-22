package domain

// MapScenario — карта-макет, на которой игра открывает партии.
type MapScenario struct {
	ID string
	MapTypeKey
}

// MapCatalog — справочник сценариев игры: getContentItems со scenarios=1,
// снят 22.12.2026. Без обучающих и удалённых. Новые карты, которых здесь нет,
// воркер лобби заведёт сам — по названию партии.
//
// Названия и скорости у разных номеров повторяются: это версии одной карты,
// и в списке они одна строка.
var MapCatalog = []MapScenario{
	{"8", MapTypeKey{"Europe 1914", 1}},
	{"33", MapTypeKey{"Europe 1910 Historic", 1}},
	{"52", MapTypeKey{"The Great War", 1}},
	{"194", MapTypeKey{"South-East Asia", 1}},
	{"223", MapTypeKey{"South America 1914", 1}},
	{"225", MapTypeKey{"Middle East 1914", 1}},
	{"486", MapTypeKey{"Battle for Western Europe", 1}},
	{"487", MapTypeKey{"Mexico and USA 1914", 1}},
	{"1232", MapTypeKey{"Battle of the Balkans", 1}},
	{"1256", MapTypeKey{"The Great War - 500 players", 1}},
	{"3715", MapTypeKey{"Tournament Island", 1}},
	{"4054", MapTypeKey{"World in flames", 1}},
	{"4309", MapTypeKey{"[Speed] - World in flames", 4}},
	{"4311", MapTypeKey{"[Dominion] - Mesopotamia", 1}},
	{"4719", MapTypeKey{"The Great War", 1}},
	{"4725", MapTypeKey{"[Event] - Arms Race", 2}},
	{"4849", MapTypeKey{"World at War", 1}},
	{"4860", MapTypeKey{"[Speed] - Mesopotamia", 4}},
	{"5614", MapTypeKey{"[Event] - Free For All", 1}},
	{"5620", MapTypeKey{"[Event] - Arms Race", 2}},
	{"5628", MapTypeKey{"[Event] - Gold Rush - The Great War", 4}},
	{"5646", MapTypeKey{"[Event] - Team Up!", 1}},
	{"5663", MapTypeKey{"Europe 1914 Historic", 1}},
	{"5665", MapTypeKey{"[Event] - All countries: All in", 1}},
	{"6070", MapTypeKey{"[Event] - Colonial Uprising", 2}},
	{"6095", MapTypeKey{"[Event] - Steel and Ice", 2}},
	{"8377", MapTypeKey{"[Event] - All countries: All in", 4}},
	{"8418", MapTypeKey{"[Event] - Rush for Europe", 6}},
	{"8437", MapTypeKey{"[Event] - Swift Strike", 10}},
	{"10106", MapTypeKey{"The Great War - 500 players", 1}},
	{"10107", MapTypeKey{"[Event] - Mexico and USA 1914", 1}},
	{"12346", MapTypeKey{"[Event] - Free For All", 3}},
	{"12369", MapTypeKey{"[Event] - Capital Rush", 2}},
	{"12371", MapTypeKey{"[Event] - Team Up!", 1}},
	{"12673", MapTypeKey{"[Event] - Crossroads of History", 6}},
	{"12849", MapTypeKey{"The Great War", 1}},
	{"13243", MapTypeKey{"Shattered America", 1}},
	{"13246", MapTypeKey{"[Event] - April Offensive", 2}},
	{"13247", MapTypeKey{"[Speed] - Free For All", 2}},
	{"13248", MapTypeKey{"[Speed] - Free For All", 4}},
	{"50410", MapTypeKey{"[Speed] - Shattered America", 4}},
	{"50411", MapTypeKey{"[Speed] - The Great War", 4}},
	{"54452", MapTypeKey{"[Event] - Rush for Europe 24x", 24}},
}

var catalogTitles = func() map[string]string {
	m := make(map[string]string, len(MapCatalog))
	for _, s := range MapCatalog {
		m[s.ID] = s.Title
	}
	return m
}()

// CatalogTitle — название карты по номеру сценария.
func CatalogTitle(scenarioID string) (string, bool) {
	title, ok := catalogTitles[scenarioID]
	return title, ok
}

// CatalogTypes — типы карт справочника без повторов.
func CatalogTypes() []MapType {
	seen := make(map[MapTypeKey]bool, len(MapCatalog))
	var out []MapType
	for _, s := range MapCatalog {
		if !seen[s.MapTypeKey] {
			seen[s.MapTypeKey] = true
			out = append(out, MapType{MapTypeKey: s.MapTypeKey, ScenarioID: s.ID})
		}
	}
	return out
}
