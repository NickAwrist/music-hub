package song

import (
	"slices"
	"strings"
	"time"
)

const (
	titleWeight   = 0.45
	artistWeight  = 0.30
	albumWeight   = 0.25
	versionWeight = 0.15

	// Minimum scores below which a candidate is rejected as a different song.
	titleFloor  = 0.6
	artistFloor = 0.5
	textFloor   = 0.5
	// Maximum score for a match that should remain ambiguous rather than auto-play.
	unsureScore = playScore - 0.01

	SameRecordingSlack = 2 * time.Second
)

// target holds a pre-parsed query for scoring against candidates.
type target struct {
	title    name
	artist   string // As written, not normalized.
	film     string // Artist query treated as a film/album name when no artist matches.
	album    string // Normalized, without words such as "soundtrack".
	version  string // Normalized.
	versions []string
	text     string // Free-text query; other fields are empty when set.
}

func newTarget(q Query) target {
	if strings.TrimSpace(q.Title) == "" {
		words := parseName(q.Text)
		return target{text: Fold(q.Text), versions: append(versionsIn(Fold(q.Text)), words.versions...)}
	}
	t := target{title: parseName(q.Title), artist: q.Artist, version: Fold(q.Version)}
	t.album = albumBase(q.Album)
	if q.Album == "" {
		t.album = t.title.origin
	}
	var asked name
	asked.addVersions(t.title.versions...)
	asked.addVersions(albumVersions(q.Album)...)
	if t.version != "" {
		if kinds := versionsIn(t.version); len(kinds) > 0 {
			asked.addVersions(kinds...)
		} else if m := generic.FindStringSubmatch(t.version); m != nil {
			asked.addVersions(m[1])
		} else if !neutral.MatchString(t.version) {
			asked.addVersions(t.version)
		}
	}
	t.versions = asked.versions
	return t
}

// versionsOf extracts non-standard version tags from c. When artistKnown is true,
// album words like "Lullabies" or "Covers" do not count as versions.
func versionsOf(c Candidate, artistKnown bool) []string {
	n := parseName(c.Title)
	n.addVersions(albumVersions(c.Album)...)
	if !artistKnown {
		hint := standIns.FindString(Fold(c.Artist))
		if hint == "" && albumBase(c.Album) != n.base {
			hint = standIns.FindString(Fold(c.Album))
		}
		n.addVersions(versionsIn(hint)...)
	}
	slices.SortStableFunc(n.versions, func(a, b string) int { return versionRank(a) - versionRank(b) })
	return n.versions
}

func versionRank(kind string) int {
	for i, k := range versionKinds {
		if k.name == kind {
			return i
		}
	}
	return len(versionKinds)
}

// allows checks that versions match the query's requested versions.
// Free-text queries permit mentioned versions without requiring them.
func (t target) allows(versions []string) bool {
	for _, v := range versions {
		if !slices.Contains(t.versions, v) {
			return false
		}
	}
	if t.text != "" {
		return true
	}
	for _, v := range t.versions {
		if !slices.Contains(versions, v) {
			return false
		}
	}
	return true
}

// score returns a candidate match score in [0, 1], or ok=false if below threshold.
func (t target) score(c Candidate) (score float64, ok bool) {
	if t.text != "" {
		score = t.scoreText(c)
		return score, score >= textFloor
	}
	title := t.scoreTitle(c)
	if title < titleFloor {
		return 0, false
	}
	total, weight := title*titleWeight, titleWeight
	if t.artist != "" {
		artist := max(scoreArtist(t.artist, c), scoreAlbum(t.film, c))
		if artist < artistFloor {
			return 0, false
		}
		total, weight = total+artist*artistWeight, weight+artistWeight
	}
	if t.album != "" {
		total, weight = total+scoreAlbum(t.album, c)*albumWeight, weight+albumWeight
	}
	if t.version != "" {
		total, weight = total+t.scoreVersion(c)*versionWeight, weight+versionWeight
	}
	return total / weight, true
}

func (t target) scoreTitle(c Candidate) float64 {
	n := parseName(c.Title)
	if squash(n.full) == squash(t.title.full) {
		return 1
	}
	if t.album != "" && slices.ContainsFunc(n.parts, func(p string) bool { return containsPhrase(p, t.album) }) {
		// Handle titles suffixed with the film name, e.g. "One Summer's Day - Spirited Away".
		rest := strings.TrimSpace(strings.Replace(" "+n.full+" ", " "+t.album+" ", " ", 1))
		if rest == t.title.full {
			return 1
		}
	}
	if len(n.parts) == 2 && n.parts[1] == t.title.full && t.album != "" && scoreAlbum(t.album, c) >= 0.95 {
		return 1 // Handle soundtrack prefixes, e.g. "Opening Song - Merry-Go-Round of Life".
	}
	if n.base == t.title.base || slices.Contains(n.parts, t.title.full) {
		return 0.8
	}
	return 0.9 * likeness(n.full, t.title.full)
}

func squash(s string) string { return strings.ReplaceAll(s, " ", "") }

func scoreArtist(asked string, c Candidate) float64 {
	return max(scoreCredit(asked, c.Artist), min(0.95, scoreCredit(asked, c.AlbumArtist)))
}

func scoreCredit(asked, credit string) float64 {
	a, c := Fold(asked), Fold(credit)
	if c == "" {
		return 0
	}
	if a == c || sameWords(a, c) {
		return 1
	}
	members := credits(credit)
	inCredit := func(who string) bool {
		return slices.ContainsFunc(members, func(m string) bool { return m == who || sameWords(m, who) })
	}
	askedMembers := credits(asked)
	switch {
	case inCredit(a), !slices.ContainsFunc(askedMembers, func(m string) bool { return !inCredit(m) }):
		return 0.95
	case slices.ContainsFunc(members, func(m string) bool { return strings.HasSuffix(m, " "+a) }):
		return 0.93 // a last name on its own
	case slices.ContainsFunc(askedMembers, inCredit):
		return 0.85
	case containsPhrase(c, a):
		return 0.7
	}
	if l := likeness(a, c); l >= 0.85 {
		return 0.9 * l
	}
	return 0
}

func scoreAlbum(asked string, c Candidate) float64 {
	if asked == "" {
		return 0
	}
	album := albumBase(c.Album)
	if album == asked {
		return 1
	}
	if containsPhrase(parseName(c.Album).base, asked) {
		return 0.95
	}
	// Mentioned only in a title note (e.g. "From Howl's Moving Castle"), not the soundtrack album itself.
	n := parseName(c.Title)
	if containsPhrase(Fold(c.Album), asked) || containsPhrase(n.origin, asked) || slices.ContainsFunc(n.parts, func(p string) bool { return containsPhrase(p, asked) }) {
		return 0.6
	}
	if l := likeness(album, asked); l >= 0.85 {
		return 0.9 * l
	}
	return 0
}

func (t target) scoreVersion(c Candidate) float64 {
	return coverage(t.version, Fold(c.Title+" "+c.Album)+" version ver")
}

func (t target) scoreText(c Candidate) float64 {
	n := parseName(c.Title)
	// Ignore connector words "by" and "from" when computing query word coverage.
	everything := Fold(strings.Join([]string{c.Title, c.Artist, c.AlbumArtist, c.Album}, " ")) + " by from"
	artist := 0.0
	for _, member := range append(credits(c.Artist), credits(c.AlbumArtist)...) {
		if coverage(member, t.text) == 1 {
			artist = 1
		}
	}
	found := coverage(t.text, everything)
	score := 0.40*found + 0.35*coverage(n.base, t.text) + 0.25*artist
	if found < 1 {
		// Cap below auto-play threshold when any query word is unmatched.
		score = min(score, unsureScore)
	}
	return score
}

func coverage(a, b string) float64 {
	wanted, have := strings.Fields(a), strings.Fields(b)
	if len(wanted) == 0 {
		return 0
	}
	found := 0
	for _, w := range wanted {
		if slices.Contains(have, w) {
			found++
		}
	}
	return float64(found) / float64(len(wanted))
}

// SameRecording reports whether a and b represent the same recording across releases.
func SameRecording(a, b Song) bool {
	return sameRecording(Candidate{Song: a}, Candidate{Song: b})
}

func sameRecording(a, b Candidate) bool {
	if (a.Duration - b.Duration).Abs() > SameRecordingSlack {
		return false
	}
	x, y := parseName(a.Title), parseName(b.Title)
	if squash(x.full) != squash(y.full) || !sameWords(strings.Join(x.versions, " "), strings.Join(y.versions, " ")) {
		return false
	}
	people := append(credits(a.Artist), credits(a.AlbumArtist)...)
	return slices.ContainsFunc(append(credits(b.Artist), credits(b.AlbumArtist)...), func(who string) bool {
		return who != "various artists" && slices.Contains(people, who)
	})
}
