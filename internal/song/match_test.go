package song

import (
	"slices"
	"testing"
	"time"
)

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"One Summer’s Day":        "one summers day",
		"Merry-Go-Round of Life":  "merry go round of life",
		"Beyoncé & JAY‐Z":         "beyonce and jay z",
		"Ｒｅｐｒｉｓｅ！":                "reprise",
		"Sigur Rós — Hoppípolla!": "sigur ros hoppipolla",
		"人生のメリーゴーランド":             "人生のメリーゴーランド",
	} {
		if got := Fold(in); got != want {
			t.Errorf("Fold(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVersionsOf(t *testing.T) {
	for _, tc := range []struct {
		title, artist, album string
		known                bool
		want                 []string
	}{
		{title: "Divenire", album: "Divenire (Bonus Track Version)"},
		{title: "Hotel California (2013 Remaster)", album: "To the Limit"},
		{title: `Reprise (From "Spirited Away")`, album: "A Symphonic Celebration (Music from the Studio Ghibli Films)"},
		{title: "Fast Car (feat. Dakota) [Radio Edit]", want: []string{"edit"}},
		{title: "Stay feat. Rihanna (Live)", want: []string{"live"}},
		{title: "Stay ft. Rihanna - Live at Home", want: []string{"live"}},
		{title: "Stay feat. Rihanna (of Barbados) & Drake"},
		{title: "Divenire (Live)", album: "Live in Berlin", want: []string{"live"}},
		{title: "Experience", album: "The Summer Portraits Live", want: []string{"live"}},
		{title: "Victory", album: "Live - An Epic Music Experience", want: []string{"live"}},
		{title: "Live Forever", album: "Definitely Maybe"},
		{title: "Violet", album: "Live Through This"},
		{title: `Song (From "Howl's Moving Castle") [Live at Seoul (2018 Remastered Version)]`, want: []string{"live"}},
		{title: "Style (Taylor's Version)", album: "1989 (Taylor's Version)", want: []string{"taylors"}},
		{title: "Merry-Go-Round of Life - Instrumental", want: []string{"instrumental"}},
		{title: "Experience (Starkey Remix / Remastered 2020)", want: []string{"remix"}},
		{title: "Hello", artist: "8-Bit Arcade", album: "Hello", want: []string{"8-bit"}},
		{title: "Reprise", artist: "Someone", album: "Ghibli Lullabies", want: []string{"lullaby"}},
		{title: "Little Sister", artist: "Queens of the Stone Age", album: "Lullabies to Paralyze", known: true},
		{title: "Tribute", artist: "Tenacious D", album: "Tribute - Single"},
	} {
		got := versionsOf(Candidate{Song: Song{Title: tc.title, Artist: tc.artist, Album: tc.album}}, tc.known)
		if !slices.Equal(got, tc.want) {
			t.Errorf("versionsOf(%q on %q) = %v, want %v", tc.title, tc.album, got, tc.want)
		}
	}
}

func TestOnlySureMatchesArePlayed(t *testing.T) {
	recording := func(title, artist, album string, seconds int) Candidate {
		return Candidate{Song: Song{Title: title, Artist: artist, Album: album, Duration: time.Duration(seconds) * time.Second,
			Sources: []Source{{Provider: ProviderAppleMusic, ExternalID: title + artist + album}}}}
	}
	for _, tc := range []struct {
		name  string
		query Query
		pool  []Candidate
		sure  bool
	}{
		{"same recording on two albums", Query{Title: "Kiss", Artist: "Prince"},
			[]Candidate{recording("Kiss", "Prince", "Parade", 226), recording("Kiss", "Prince", "Hits", 227)}, true},
		{"two recordings", Query{Title: "Kiss", Artist: "Prince"},
			[]Candidate{recording("Kiss", "Prince", "Parade", 226), recording("Kiss", "Prince", "Other", 300)}, false},
		{"another artist whose name starts the same", Query{Title: "Kiss", Artist: "Prince"},
			[]Candidate{recording("Kiss", "Prince Royce", "Five", 200)}, false},
		{"misspelt title", Query{Title: "Divinire", Artist: "Ludovico Einaudi"},
			[]Candidate{recording("Divenire", "Ludovico Einaudi", "Divenire", 402)}, false},
		{"wrong album", Query{Title: "Kiss", Artist: "Prince", Album: "1999"},
			[]Candidate{recording("Kiss", "Prince", "Parade", 226)}, false},
		{"title starting with a bracket", Query{Title: "I Can't Get No Satisfaction", Artist: "The Rolling Stones"},
			[]Candidate{recording("(I Can't Get No) Satisfaction", "The Rolling Stones", "Out of Our Heads", 222)}, true},
		{"a free word that fits nothing", Query{Text: "Time Hans Zimmer Interstellar"},
			[]Candidate{recording("Time", "Hans Zimmer", "Inception", 275)}, false},
		{"free words naming a version that isn't there", Query{Text: "Reprise Joe Hisaishi live"},
			[]Candidate{recording("Reprise", "Joe Hisaishi", "Spirited Away", 293)}, false},
		{"free words that all fit", Query{Text: "Time by Hans Zimmer from Inception"},
			[]Candidate{recording("Time", "Hans Zimmer", "Inception", 275)}, true},
		{"a label on the film's own album", Query{Title: "Waltz", Artist: "Hisaishi", Album: "Castle"},
			[]Candidate{recording("Opening Song - Waltz", "Joe Hisaishi", "Castle (Original Soundtrack)", 153),
				recording(`Waltz (From "Castle")`, "Joe Hisaishi", `Waltz (From "Castle") - Single`, 164)}, true},
		{"last name shared by two artists", Query{Title: "You", Artist: "Simon"},
			[]Candidate{recording("You", "Paul Simon", "A", 200), recording("You", "Carly Simon", "B", 210)}, false},
	} {
		if got := rank(tc.query, tc.pool); got.sure() != tc.sure {
			t.Errorf("%s: sure = %v, want %v (%+v)", tc.name, got.sure(), tc.sure, got.matches)
		}
	}
}
