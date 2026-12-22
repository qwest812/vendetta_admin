package domain

import "strings"

// LobbyLang — языковой раздел лобби игры.
type LobbyLang struct{ Code, Name string }

// LobbyLangs — языки игры. Какие разделы у сайта на самом деле непустые,
// видно только по числу партий, поэтому оно показано рядом с галочкой.
var LobbyLangs = []LobbyLang{
	{"ru", "Русский"}, {"en", "English"}, {"de", "Deutsch"}, {"fr", "Français"},
	{"es", "Español"}, {"it", "Italiano"}, {"pl", "Polski"}, {"pt", "Português"},
	{"nl", "Nederlands"}, {"tr", "Türkçe"}, {"hu", "Magyar"}, {"ar", "العربية"},
	{"ja", "日本語"},
}

// SplitLangs разбирает список кодов через запятую, без пустых и повторов.
func SplitLangs(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, l := range strings.Split(raw, ",") {
		if l = strings.TrimSpace(l); l != "" && !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	return out
}
