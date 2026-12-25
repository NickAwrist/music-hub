package song

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/NickAwrist/music-hub/internal/fault"
)

const (
	playScore  = 0.90
	playLead   = 0.10
	maxChoices = 5
	maxMatches = 50
	rounding   = 1e-9
)

// MaxRequests is the maximum number of songs allowed in one batch request.
const MaxRequests = 100

// Finder resolves queries to a single recording or ranked choices.
type Finder struct {
	catalog Catalog
	songs   Repository
}

func NewFinder(catalog Catalog, songs Repository) *Finder {
	return &Finder{catalog: catalog, songs: songs}
}

// Resolution holds a resolved song, ambiguous choices, or filtered-out version names.
type Resolution struct {
	Song          *Song
	Choices       []Match
	OtherVersions []string // Set only when no allowed version matched.
}

// NotFoundMessage formats a not-found message, listing filtered-out versions if any exist.
func (r Resolution) NotFoundMessage() string {
	if len(r.OtherVersions) == 0 {
		return "No song fits that."
	}
	return "No song fits that. These other versions exist, ask for one by name: " + strings.Join(r.OtherVersions, "; ") + "."
}

// Resolver resolves song requests.
type Resolver interface {
	Resolve(ctx context.Context, r Request) (Resolution, error)
}

// Answer holds the per-item result of ResolveAll.
type Answer struct {
	Song    *Song
	Choices []Match
	Message string
	Err     *fault.Error
}

// ResolveAll resolves requests sequentially; individual lookup errors do not abort the batch.
func ResolveAll(ctx context.Context, finder Resolver, requests []Request) ([]Answer, error) {
	if len(requests) > MaxRequests {
		return nil, fault.New(fault.InvalidRequest, "song.resolve", "Add %d songs at a time at most.", MaxRequests)
	}
	for _, r := range requests {
		if err := r.check(); err != nil {
			return nil, err
		}
	}
	answers := make([]Answer, len(requests))
	for i, r := range requests {
		found, err := finder.Resolve(ctx, r)
		switch a := &answers[i]; {
		case err != nil && ctx.Err() != nil:
			return nil, err
		case err != nil:
			a.Err = fault.Handle("song.resolve", err)
			a.Message = a.Err.Message
		case found.Song != nil:
			a.Song = found.Song
		case len(found.Choices) > 0:
			a.Choices = found.Choices
			a.Message = "Not sure which song is meant. Nothing was added for it."
		default:
			a.Message = found.NotFoundMessage()
		}
	}
	return answers, nil
}

// Resolve finds a single matching recording or returns up to 5 ranked choices.
func (f *Finder) Resolve(ctx context.Context, r Request) (Resolution, error) {
	if err := r.check(); err != nil {
		return Resolution{}, err
	}
	if r.ID != "" {
		s, err := f.songs.Song(ctx, r.ID)
		if errors.Is(err, fault.NotFound) {
			return Resolution{}, nil
		}
		if err != nil {
			return Resolution{}, err
		}
		return Resolution{Song: &s}, nil
	}
	found, err := f.find(ctx, r.Query)
	if err != nil {
		return Resolution{}, err
	}
	if len(found.matches) == 0 {
		return Resolution{OtherVersions: found.otherVersions}, nil
	}
	if found.sure() {
		matches, err := f.save(ctx, found.matches[:1])
		if err != nil {
			return Resolution{}, err
		}
		return Resolution{Song: &matches[0].Song}, nil
	}
	choices, err := f.save(ctx, found.matches[:min(maxChoices, len(found.matches))])
	return Resolution{Choices: choices}, err
}

// Search returns up to min(limit, maxMatches) ranked matches without selecting one.
func (f *Finder) Search(ctx context.Context, q Query, limit int) ([]Match, error) {
	if err := (Request{Query: q}).check(); err != nil {
		return nil, err
	}
	found, err := f.find(ctx, q)
	if err != nil {
		return nil, err
	}
	return f.save(ctx, found.matches[:min(limit, maxMatches, len(found.matches))])
}

// BySource looks up a song by provider external ID, falling back to the catalog if not stored.
func (f *Finder) BySource(ctx context.Context, p Provider, externalID string) (Song, error) {
	s, err := f.songs.SongBySource(ctx, p, externalID)
	if !errors.Is(err, fault.NotFound) || p != f.catalog.Provider() {
		return s, err
	}
	c, err := f.catalog.Lookup(ctx, externalID)
	if err != nil {
		return Song{}, err
	}
	c.Version = strings.Join(versionsOf(c, true), ", ")
	return f.songs.SaveSong(ctx, c.credited())
}

func (f *Finder) save(ctx context.Context, matches []scored) ([]Match, error) {
	out := make([]Match, 0, len(matches))
	for _, m := range matches {
		s, err := f.songs.SaveSong(ctx, m.candidate.credited())
		if err != nil {
			return nil, err
		}
		out = append(out, Match{Song: s, Score: m.score})
	}
	return out, nil
}

type scored struct {
	candidate Candidate
	score     float64
}

type findings struct {
	matches       []scored
	otherVersions []string
}

func (f findings) sure() bool {
	if len(f.matches) == 0 || f.matches[0].score < playScore-rounding {
		return false
	}
	return len(f.matches) == 1 || f.matches[0].score-f.matches[1].score >= playLead-rounding
}

func (f *Finder) find(ctx context.Context, q Query) (findings, error) {
	if q.Artist != "" && !isLatin(q.Artist) {
		// Resolve non-Latin artist names (e.g. 久石譲 -> Joe Hisaishi) to their US catalog spelling.
		known, err := f.catalog.ArtistName(ctx, q.Artist)
		if err != nil {
			return findings{}, err
		}
		if known != "" {
			q.Artist = known
		}
	}
	var pool []Candidate
	var found findings
	for _, term := range searchTerms(q) {
		candidates, err := f.catalog.Search(ctx, term)
		if err != nil {
			return findings{}, err
		}
		for _, c := range candidates {
			if !slices.ContainsFunc(pool, func(p Candidate) bool { return slices.Equal(p.Sources, c.Sources) }) {
				pool = append(pool, c)
			}
		}
		if found = rank(q, pool); found.sure() {
			return found, nil
		}
	}
	if onlyTitle(q) {
		// Retry as free text in case artist or album was included in Title.
		if words := rank(Query{Text: q.Title}, pool); words.sure() || len(found.matches) == 0 {
			return words, nil
		}
	}
	return found, nil
}

func onlyTitle(q Query) bool {
	return q.Title != "" && q.Artist == "" && q.Album == "" && q.Version == ""
}

// searchTerms builds catalog search queries from narrowest to broadest.
func searchTerms(q Query) []string {
	join := func(words ...string) string { return strings.Join(strings.Fields(strings.Join(words, " ")), " ") }
	if strings.TrimSpace(q.Title) == "" {
		if text := join(q.Text); text != "" {
			return []string{text}
		}
		return nil
	}
	terms := []string{
		join(q.Title, q.Artist, q.Album, q.Version),
		join(q.Title, q.Artist, q.Version),
	}
	if q.Album != "" {
		// Soundtrack recordings can be buried under covers of a popular title.
		terms = append(terms, join(q.Album, "soundtrack"))
	}
	return slices.Compact(terms)
}

func rank(q Query, pool []Candidate) findings {
	t := newTarget(q)
	credited := func(c Candidate) bool { return q.Artist != "" && scoreArtist(q.Artist, c) >= 0.9 }
	if !slices.ContainsFunc(pool, credited) {
		t.film = albumBase(q.Artist)
	}
	var all []scored
	var found findings
	for _, c := range pool {
		score, ok := t.score(c)
		if !ok {
			continue
		}
		versions := versionsOf(c, credited(c))
		c.Version = strings.Join(versions, ", ")
		if !t.allows(versions) {
			other := cmp.Or(c.Version, "ordinary")
			if !slices.Contains(found.otherVersions, other) {
				found.otherVersions = append(found.otherVersions, other)
			}
			continue
		}
		all = append(all, scored{c, score})
	}
	slices.SortStableFunc(all, func(a, b scored) int {
		return cmp.Compare(b.score, a.score)
	})
	for _, m := range all {
		if !slices.ContainsFunc(found.matches, func(o scored) bool { return sameRecording(o.candidate, m.candidate) }) {
			found.matches = append(found.matches, m)
		}
	}
	return found
}
