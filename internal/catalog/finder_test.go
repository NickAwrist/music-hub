package catalog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/song"
)

// memory is a song repository for tests; it uses the Apple id as the hub id.
type memory map[string]song.Song

func (m memory) SaveSong(_ context.Context, s song.Song) (song.Song, error) {
	s.ID = "hub-" + s.ExternalID(song.ProviderAppleMusic)
	m[s.ID] = s
	return s, nil
}

func (m memory) Song(_ context.Context, id string) (song.Song, error) {
	if s, ok := m[id]; ok {
		return s, nil
	}
	return song.Song{}, fault.NotFound
}

func (m memory) SongBySource(ctx context.Context, _ song.Provider, id string) (song.Song, error) {
	return m.Song(ctx, "hub-"+id)
}

var unsafe = regexp.MustCompile(`[^\p{L}\p{N}]+`)

// fixturePath returns the recorded testdata JSON path for an iTunes API request URL.
func fixturePath(u *url.URL) string {
	q := u.Query()
	return filepath.Join("testdata", strings.ToLower(unsafe.ReplaceAllString(q.Get("entity")+" "+q.Get("term")+q.Get("id"), "-"))+".json")
}

// saved serves recorded iTunes HTTP responses from testdata.
type saved struct{ t *testing.T }

func (s saved) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := os.ReadFile(fixturePath(r.URL))
	if err != nil {
		s.t.Errorf("no saved answer for %s; run the live test with RECORD=1", r.URL)
		return nil, err
	}
	w := httptest.NewRecorder()
	_, _ = w.Write(body)
	return w.Result(), nil
}

func TestFinderFindsTheRightRecording(t *testing.T) {
	for _, w := range songs {
		t.Run(w.name, func(t *testing.T) {
			finder := song.NewFinder(NewITunes(&http.Client{Transport: saved{t}}, ITunesURL), memory{})
			check(t, finder, w)
		})
	}
}

func check(t *testing.T, finder *song.Finder, w want) {
	t.Helper()
	got, err := finder.Resolve(t.Context(), song.Request{Query: w.query})
	if err != nil {
		t.Fatal(err)
	}
	var offered []string
	for _, c := range got.Choices {
		offered = append(offered, c.Song.ExternalID(song.ProviderAppleMusic))
		t.Logf("choice %s", describe(c.Song)+" "+strconv.FormatFloat(c.Score, 'f', 3, 64))
	}
	if got.Song != nil {
		t.Logf("picked %s", describe(*got.Song))
	}
	switch {
	case w.none:
		if got.Song != nil || len(got.Choices) > 0 {
			t.Error("found something for a song that isn't there")
		}
		if w.versions != (len(got.OtherVersions) > 0) {
			t.Errorf("other versions = %v", got.OtherVersions)
		}
		t.Logf("nothing; other versions: %v", got.OtherVersions)
	case w.asks:
		if got.Song != nil {
			t.Fatal("picked a song instead of asking")
		}
		if len(offered) > 5 {
			t.Errorf("offered %d choices", len(offered))
		}
		for _, id := range w.choices {
			if !slices.Contains(offered, id) {
				t.Errorf("choices lack %s", id)
			}
		}
	case got.Song == nil:
		t.Error("did not pick a song")
	case !slices.Contains(w.ids, got.Song.ExternalID(song.ProviderAppleMusic)):
		t.Errorf("picked the wrong recording, want one of %v", w.ids)
	case w.shown != "" && got.Song.Artist != w.shown:
		t.Errorf("shows the artist as %q, want %q", got.Song.Artist, w.shown)
	}
}

func describe(s song.Song) string {
	return strings.Join([]string{s.Title, s.Artist, s.Album, s.ExternalID(song.ProviderAppleMusic), s.Version}, " | ")
}
