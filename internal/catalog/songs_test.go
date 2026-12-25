package catalog

import "github.com/NickAwrist/music-hub/internal/song"

// want specifies expected catalog resolution for a query: either ids (any album carrying that
// exact recording), asks (ambiguous), or none.
type want struct {
	name  string
	query song.Query
	// shown is the artist the hub should show for the pick, when that matters.
	shown string
	// ids are the acceptable Apple Music ids when the hub should be sure.
	ids []string
	// asks means resolution must return choices rather than pick; choices lists required IDs.
	asks    bool
	choices []string
	// none means no recording should match; versions indicates OtherVersions must be populated.
	none     bool
	versions bool
}

var songs = []want{
	// Regression cases.
	{name: "Reprise", query: song.Query{Title: "Reprise", Artist: "Joe Hisaishi", Album: "Spirited Away"}, ids: []string{"883501745"}},
	{name: "Divenire", query: song.Query{Title: "Divenire", Artist: "Ludovico Einaudi"}, ids: []string{"1452374529", "1452504877"}},
	{name: "Time from Inception", query: song.Query{Title: "Time", Artist: "Hans Zimmer", Album: "Inception"}, ids: []string{"380350246"}},
	{name: "Experience, last name only", query: song.Query{Title: "Experience", Artist: "Einaudi"}, ids: []string{"1440772740", "1696817959", "1559739399"}},
	{name: "One Summer's Day from Spirited Away", query: song.Query{Title: "One Summer's Day", Artist: "Joe Hisaishi", Album: "Spirited Away"}, ids: []string{"883501723"}},
	{name: "Victory", query: song.Query{Title: "Victory", Artist: "Two Steps from Hell"}, ids: []string{"1781233013"}},
	// Named by its film, the soundtrack beats later recordings.
	{name: "Merry-Go-Round of Life from the film", query: song.Query{Title: "Merry-Go-Round of Life", Artist: "Joe Hisaishi", Album: "Howl's Moving Castle"}, ids: []string{"883513433"}},
	{name: "Merry-Go-Round of Life from the film, no artist", query: song.Query{Title: "Merry-Go-Round of Life", Album: "Howl's Moving Castle"}, ids: []string{"883513433"}},
	// Apple credits only the players; the composer is the album's artist.
	{name: "Experience", query: song.Query{Title: "Experience", Artist: "Ludovico Einaudi"}, ids: []string{"1440772740", "1696817959"}, shown: "Ludovico Einaudi, I Virtuosi Italiani & Daniel Hope"},
	// Multiple recordings exist; without an album or film, return choices.
	{name: "One Summer's Day, no film", query: song.Query{Title: "One Summer's Day", Artist: "Joe Hisaishi"}, asks: true, choices: []string{"883501723", "1498699302"}},
	{name: "Merry-Go-Round of Life", query: song.Query{Title: "Merry-Go-Round of Life", Artist: "Joe Hisaishi"}, asks: true, choices: []string{"1498699387"}},
	{name: "Merry-Go-Round of Life on its album", query: song.Query{Title: "Merry-Go-Round of Life", Artist: "Joe Hisaishi", Album: "Freedom Piano Stories 4"}, ids: []string{"1498699387"}},

	// Alternate query shapes.
	{name: "film given as the artist", query: song.Query{Title: "Reprise", Artist: "Spirited Away"}, ids: []string{"883501745"}},
	{name: "artist in Japanese", query: song.Query{Title: "Reprise", Artist: "久石譲", Album: "Spirited Away"}, ids: []string{"883501745"}},
	{name: "free words", query: song.Query{Text: "divenire ludovico einaudi"}, ids: []string{"1452374529", "1452504877"}},
	{name: "everything in the title", query: song.Query{Title: "Victory Two Steps From Hell"}, ids: []string{"1781233013"}},

	// Ambiguous.
	{name: "Time, no artist", query: song.Query{Title: "Time"}, asks: true, choices: []string{"380350246"}},

	{name: "free words from another film", query: song.Query{Text: "Time Hans Zimmer Interstellar"}, asks: true},
	{name: "free words asking for a live one", query: song.Query{Text: "Reprise Joe Hisaishi live"}, asks: true},

	// Version filtering.
	{name: "cover trap", query: song.Query{Title: "Fast Car", Artist: "Tracy Chapman"}, ids: []string{"79565507", "1051106565"}},
	{name: "live trap", query: song.Query{Title: "Hotel California", Artist: "Eagles"}, ids: []string{"635770202", "635807597", "779290515", "1293903289", "1729270889"}},
	{name: "live when asked", query: song.Query{Title: "Divenire", Artist: "Ludovico Einaudi", Version: "Live in Berlin"}, ids: []string{"1527286672"}},
	{name: "solo piano when asked", query: song.Query{Title: "Experience", Artist: "Ludovico Einaudi", Version: "solo piano"}, ids: []string{"1696818284", "1662290130", "1860309360", "1676434443"}},
	{name: "a version that does not exist", query: song.Query{Title: "Reprise", Artist: "Joe Hisaishi", Album: "Spirited Away", Version: "karaoke"}, none: true, versions: true},
	{name: "a song the artist never made", query: song.Query{Title: "Hotel California", Artist: "Ludovico Einaudi"}, none: true},
}
