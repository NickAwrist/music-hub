package song

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// foldings maps accented Latin runes to ASCII equivalents while leaving non-Latin scripts intact.
var foldings = func() map[rune]string {
	m := map[rune]string{'ß': "ss", 'æ': "ae", 'œ': "oe", 'ø': "o", 'ł': "l", 'đ': "d", 'ð': "d", 'þ': "th", 'ı': "i", '&': " and ", '+': " and "}
	for plain, accented := range map[string]string{
		"a": "àáâãäåāăą", "c": "çćĉċč", "d": "ď", "e": "èéêëēĕėęě", "g": "ĝğġģ",
		"h": "ĥħ", "i": "ìíîïĩīĭį", "j": "ĵ", "k": "ķ", "l": "ĺļľ", "n": "ñńņň",
		"o": "òóôõöōŏő", "r": "ŕŗř", "s": "śŝşšș", "t": "ţťț", "u": "ùúûüũūŭůűų",
		"w": "ŵ", "y": "ýÿŷ", "z": "źżž",
	} {
		for _, r := range accented {
			m[r] = plain
		}
	}
	return m
}()

// Fold normalizes s for comparison and sorting: lowercased, stripped of accents and apostrophes,
// with other punctuation collapsed to single spaces.
func Fold(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= '！' && r <= '～' { // Convert full-width ASCII forms.
			r = unicode.ToLower(r - '！' + '!')
		}
		folded, ok := foldings[r]
		switch {
		case ok:
			b.WriteString(folded)
		case strings.ContainsRune("'’‘`ʼ", r), unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r), unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// Version kinds filtered out unless explicitly requested; order defines display order.
var versionKinds = []struct {
	name    string
	pattern *regexp.Regexp
}{
	{"live", regexp.MustCompile(`\blive\b|\bunplugged\b|\bin concert\b`)},
	{"remix", regexp.MustCompile(`\bremix(es|ed)?\b|\brmx\b|\bbootleg\b|\bmashup\b|\brework(ed)?\b`)},
	{"karaoke", regexp.MustCompile(`\bkaraoke\b|\bbacking track\b|\bin the style of\b|\b(made famous|originally performed) by\b`)},
	{"cover", regexp.MustCompile(`\bcovers?\b`)},
	{"tribute", regexp.MustCompile(`\btribute\b`)},
	{"sped up", regexp.MustCompile(`\bspe?ed up\b|\bnightcore\b`)},
	{"slowed", regexp.MustCompile(`\bslowed\b|\breverb\b`)},
	{"8-bit", regexp.MustCompile(`\b(8|16) ?bit\b|\bchiptune\b`)},
	{"lullaby", regexp.MustCompile(`\blullab(y|ies)\b|\bmusic box\b`)},
	{"instrumental", regexp.MustCompile(`\binstrumental\b`)},
	{"acoustic", regexp.MustCompile(`\bacoustic\b`)},
	{"a cappella", regexp.MustCompile(`\ba ?cap+ella\b`)},
	{"demo", regexp.MustCompile(`\bdemo\b`)},
	{"piano", regexp.MustCompile(`\bpiano\b`)},
	{"orchestral", regexp.MustCompile(`\borchestral?\b|\bsymphonic\b|\bstring quartet\b`)},
	{"arrangement", regexp.MustCompile(`\barr\b|\barranged\b|\barrangement\b|\btranscr(iption)?\b`)},
	{"reimagined", regexp.MustCompile(`\breimagin(ed|ing)\b|\brecomposed\b`)},
	{"alternate", regexp.MustCompile(`\balternat(e|ive)\b|\bouttake\b|\brehearsal\b`)},
	{"extended", regexp.MustCompile(`\bextended\b`)},
	{"edit", regexp.MustCompile(`\bedit\b|\btv size\b`)},
	{"session", regexp.MustCompile(`\bsessions?\b`)},
}

var (
	// Exclude "live" used as a verb (e.g. "live forever").
	liveVerb = regexp.MustCompile(`\blive (your|my|our|and|for|like|to|forever|life|a|it|without)\b`)
	neutral  = regexp.MustCompile(`\b(re)?master(ed)?\b|\bdeluxe\b|\bbonus\b|\bexplicit\b|\bclean\b|\bmono\b|\bstereo\b|\banniversary\b|\bedition\b|\b(album|original|single|full|main) (version|mix)\b`)
	guest    = regexp.MustCompile(`^(feat|ft|featuring|with)\b`)
	origin   = regexp.MustCompile(`^(ot|theme from|music from|from|aus)\b ?|\b(original )?(motion picture )?soundtrack\b`)
	generic  = regexp.MustCompile(`^(.+) (version|ver|mix)$`)

	guestTail = regexp.MustCompile(`(?i)\s(feat|ft|featuring)\b\.?\s.*$`)
	dash      = regexp.MustCompile(`\s+[-–—]\s+`)
	liveAlbum = regexp.MustCompile(`^live$|^live (at|in|from|on)\b|\blive (at|in|from)\b| live$|\bconcert$|\bin concert\b|\bunplugged\b`)
	livePunct = regexp.MustCompile(`(?i)^live\s*[-–—:]`)
	standIns  = regexp.MustCompile(`\bkaraoke\b|\btribute\b|\b(8|16) ?bit\b|\blullab(y|ies)\b|\bcovers\b|\bcover version\b|\bmusic box\b|\bmade famous by\b`)
	filler    = regexp.MustCompile(`\b(the )?(original )?(motion picture |film |movie )?(soundtrack|sountrack|score|ost|movie|film)\b`)
)

func versionsIn(note string) []string {
	note = liveVerb.ReplaceAllString(note, " ")
	var kinds []string
	for _, k := range versionKinds {
		if k.pattern.MatchString(note) {
			kinds = append(kinds, k.name)
		}
	}
	return kinds
}

// name holds normalized components parsed from a track or album title.
type name struct {
	base     string   // Title without bracketed notes.
	full     string   // Title including non-metadata bracketed notes.
	parts    []string // Subtitles and dash-separated segments.
	origin   string   // Film or show extracted from origin notes.
	versions []string
}

func parseName(raw string) name {
	var n name
	var base, full []string
	guests := false // Ignore text after "feat." except recording metadata notes.
	for _, p := range splitNotes(raw) {
		if !p.note {
			segments := dash.Split(p.text, -1)
			for i, segment := range segments {
				if guests && i == 0 {
					continue
				}
				if tail := guestTail.FindStringIndex(segment); tail != nil {
					segment, guests = segment[:tail[0]], true
				}
				text := Fold(segment)
				if text == "" {
					continue
				}
				if i > 0 && n.takeNote(text) {
					continue
				}
				base, full = append(base, text), append(full, text)
				if len(segments) > 1 {
					n.parts = append(n.parts, text)
				}
			}
			continue
		}
		if text := Fold(p.text); text != "" && !n.takeNote(text) && !guests {
			full = append(full, text)
			n.parts = append(n.parts, text)
		}
	}
	n.base, n.full = strings.Join(base, " "), strings.Join(full, " ")
	if n.base == "" {
		n.base = n.full
	}
	if n.full == "" { // Fallback when the entire title was parsed as notes (e.g. "(Live)").
		n.base = Fold(raw)
		n.full = n.base
	}
	return n
}

func (n *name) takeNote(note string) bool {
	switch {
	case guest.MatchString(note):
		return true
	case origin.MatchString(note):
		n.origin = strings.TrimSpace(n.origin + " " + strings.TrimSpace(origin.ReplaceAllString(note, " ")))
		return true
	}
	if kinds := versionsIn(note); len(kinds) > 0 {
		n.addVersions(kinds...)
		return true
	}
	if neutral.MatchString(note) {
		return true
	}
	if m := generic.FindStringSubmatch(note); m != nil {
		n.addVersions(m[1])
		return true
	}
	return false
}

func (n *name) addVersions(kinds ...string) {
	for _, k := range kinds {
		if !slices.Contains(n.versions, k) {
			n.versions = append(n.versions, k)
		}
	}
}

type piece struct {
	text string
	note bool
}

// splitNotes splits s into plain and bracketed-note segments in order, handling nested brackets.
func splitNotes(s string) []piece {
	var out []piece
	depth := 0
	var b strings.Builder
	flush := func() {
		if strings.TrimSpace(b.String()) != "" {
			out = append(out, piece{b.String(), depth > 0})
		}
		b.Reset()
	}
	for _, r := range s {
		switch r {
		case '(', '[', '{', '（', '【':
			flush()
			depth++
		case ')', ']', '}', '）', '】':
			flush()
			depth = max(0, depth-1)
		default:
			b.WriteRune(r)
		}
	}
	flush()
	return out
}

func albumVersions(album string) []string {
	var n name
	for _, p := range splitNotes(album) {
		if text := Fold(p.text); p.note && !origin.MatchString(text) {
			n.addVersions(versionsIn(text)...)
		} else if liveAlbum.MatchString(text) || livePunct.MatchString(strings.TrimSpace(p.text)) {
			n.addVersions("live")
		}
	}
	return n.versions
}

var release = regexp.MustCompile(`(?i)\s+-\s+(single|ep)\s*$`)

// albumBase returns the normalized album name without notes or generic soundtrack words.
func albumBase(album string) string {
	base := parseName(release.ReplaceAllString(album, "")).base
	if stripped := strings.TrimSpace(filler.ReplaceAllString(base, "")); stripped != "" {
		return strings.Join(strings.Fields(stripped), " ")
	}
	return base
}

var creditSplit = regexp.MustCompile(`(?i)\s*[,&+/;、]\s*|\s+(?:and|x|vs\.?|feat\.?|ft\.?|featuring|with)\s+`)

func credits(artist string) []string {
	var out []string
	for _, member := range creditSplit.Split(artist, -1) {
		if m := Fold(member); m != "" {
			out = append(out, m)
		}
	}
	return out
}

func containsPhrase(text, phrase string) bool {
	return phrase != "" && strings.Contains(" "+text+" ", " "+phrase+" ")
}

func sameWords(a, b string) bool {
	x, y := strings.Fields(a), strings.Fields(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// likeness returns normalized Levenshtein similarity in [0, 1].
func likeness(a, b string) float64 {
	x, y := []rune(a), []rune(b)
	longest := max(len(x), len(y))
	if longest == 0 {
		return 1
	}
	row := make([]int, len(y)+1)
	for j := range row {
		row[j] = j
	}
	for i, r := range x {
		diagonal := row[0]
		row[0] = i + 1
		for j, s := range y {
			cost := diagonal
			if r != s {
				cost++
			}
			diagonal = row[j+1]
			row[j+1] = min(cost, row[j]+1, row[j+1]+1)
		}
	}
	return 1 - float64(row[len(y)])/float64(longest)
}

func isLatin(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) {
			return false
		}
	}
	return true
}
