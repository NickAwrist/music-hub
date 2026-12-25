package catalog

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/NickAwrist/music-hub/internal/fault"
)

type answer func(*http.Request) (*http.Response, error)

func (a answer) RoundTrip(r *http.Request) (*http.Response, error) { return a(r) }

func reply(status int, body string) answer {
	return func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	}
}

func TestITunesTroubleIsAPlainError(t *testing.T) {
	for name, transport := range map[string]answer{
		"forbidden": reply(403, ""),
		"too many":  reply(429, ""),
		"broken":    reply(200, "<html>"),
		"timeout":   func(*http.Request) (*http.Response, error) { return nil, context.DeadlineExceeded },
	} {
		_, err := NewITunes(&http.Client{Transport: transport}, ITunesURL).Search(t.Context(), "time")
		if !errors.Is(err, fault.SearchUnavailable) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestITunesCachesAndLimits(t *testing.T) {
	calls := 0
	c := NewITunes(&http.Client{Transport: answer(func(r *http.Request) (*http.Response, error) {
		calls++
		return reply(200, `{"results":[]}`)(r)
	})}, ITunesURL)
	now := time.Now()
	c.now = func() time.Time { return now }
	search := func(term string) error { _, err := c.Search(t.Context(), term); return err }

	for range 3 {
		if err := search("same"); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("%d calls for one term, want 1", calls)
	}
	for i := 1; i < callsPerMinute; i++ {
		if err := search(strings.Repeat("x", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := search("one too many"); !errors.Is(err, fault.SearchUnavailable) {
		t.Fatalf("over the limit: err = %v", err)
	}
	if err := search("same"); err != nil {
		t.Fatalf("a cached answer needs no call: %v", err)
	}
	now = now.Add(time.Minute)
	if err := search("one too many"); err != nil {
		t.Fatalf("a minute later: %v", err)
	}
}

func TestSongsThatCannotStreamAreDropped(t *testing.T) {
	c := NewITunes(&http.Client{Transport: reply(200, `{"results":[
		{"kind":"song","trackId":1,"trackName":"A","isStreamable":true},
		{"kind":"song","trackId":2,"trackName":"B","isStreamable":false},
		{"kind":"music-video","trackId":3,"trackName":"C","isStreamable":true}]}`)}, ITunesURL)
	got, err := c.Search(t.Context(), "a")
	if err != nil || len(got) != 1 || got[0].Title != "A" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestLookupAllAsksOnceAndKeepsWhatCannotStream(t *testing.T) {
	var asked []string
	c := NewITunes(&http.Client{Transport: answer(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.Query().Get("id"))
		return reply(200, `{"results":[{"kind":"song","trackId":2,"trackName":"B","artworkUrl100":"https://a/100x100bb.jpg","isStreamable":false}]}`)(r)
	})}, ITunesURL)
	got, err := c.LookupAll(t.Context(), []string{"1", "i.upload", "2"})
	if err != nil || len(got) != 1 || got[0].Sources[0].ArtworkURL != "https://a/600x600bb.jpg" {
		t.Errorf("%+v, %v", got, err)
	}
	if len(asked) != 1 || asked[0] != "1,2" {
		t.Errorf("asked %q", asked)
	}
}
