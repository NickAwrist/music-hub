// Package catalog queries music catalog APIs.
package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/song"
)

const (
	// ITunesURL is the base URL for Apple's public iTunes Search API.
	ITunesURL     = "https://itunes.apple.com"
	itunesCountry = "US"

	callsPerMinute = 20
	callTimeout    = 10 * time.Second
	maxAnswerBytes = 8 << 20

	cacheFor  = 24 * time.Hour
	cacheSize = 500
)

// ITunes queries Apple's public search API. Its track IDs are Apple Music catalog IDs.
type ITunes struct {
	client *http.Client
	url    string
	now    func() time.Time

	mu    sync.Mutex
	calls []time.Time
	cache map[string]cached
}

type cached struct {
	results []itunesResult
	at      time.Time
}

func NewITunes(client *http.Client, url string) *ITunes {
	return &ITunes{client: client, url: url, now: time.Now, cache: map[string]cached{}}
}

type itunesResult struct {
	Kind                 string    `json:"kind,omitempty"`
	TrackID              int64     `json:"trackId,omitempty"`
	TrackName            string    `json:"trackName,omitempty"`
	ArtistName           string    `json:"artistName"`
	CollectionName       string    `json:"collectionName,omitempty"`
	CollectionArtistName string    `json:"collectionArtistName,omitempty"`
	ArtworkURL100        string    `json:"artworkUrl100,omitempty"`
	TrackTimeMillis      int64     `json:"trackTimeMillis,omitempty"`
	ReleaseDate          time.Time `json:"releaseDate,omitzero"`
	IsStreamable         bool      `json:"isStreamable,omitempty"`
}

func (c *ITunes) Provider() song.Provider { return song.ProviderAppleMusic }

func (c *ITunes) Search(ctx context.Context, term string) ([]song.Candidate, error) {
	results, err := c.get(ctx, "/search", url.Values{
		"term": {term}, "entity": {"song"}, "country": {itunesCountry}, "limit": {"50"},
	})
	if err != nil {
		return nil, err
	}
	return candidates(streamable(results)), nil
}

func (c *ITunes) Lookup(ctx context.Context, externalID string) (song.Candidate, error) {
	results, err := c.get(ctx, "/lookup", url.Values{
		"id": {externalID}, "entity": {"song"}, "country": {itunesCountry},
	})
	if err != nil {
		return song.Candidate{}, err
	}
	for _, found := range candidates(streamable(results)) {
		if found.ExternalID(song.ProviderAppleMusic) == externalID {
			return found, nil
		}
	}
	return song.Candidate{}, fault.New(fault.NotFound, "catalog.lookup", "Apple Music has no song %s.", externalID)
}

// LookupAll looks up multiple numeric catalog IDs in one request. Missing IDs are omitted.
func (c *ITunes) LookupAll(ctx context.Context, externalIDs []string) ([]song.Candidate, error) {
	var ids []string
	for _, id := range externalIDs {
		if _, err := strconv.ParseUint(id, 10, 64); err == nil { // Non-numeric IDs fail the entire batch lookup.
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	results, err := c.get(ctx, "/lookup", url.Values{
		"id": {strings.Join(ids, ",")}, "entity": {"song"}, "country": {itunesCountry},
	})
	if err != nil {
		return nil, err
	}
	return candidates(results), nil
}

func (c *ITunes) ArtistName(ctx context.Context, name string) (string, error) {
	results, err := c.get(ctx, "/search", url.Values{
		"term": {name}, "entity": {"musicArtist"}, "country": {itunesCountry}, "limit": {"1"},
	})
	if err != nil || len(results) == 0 {
		return "", err
	}
	return results[0].ArtistName, nil
}

func streamable(results []itunesResult) []itunesResult {
	var out []itunesResult
	for _, r := range results {
		if r.IsStreamable {
			out = append(out, r)
		}
	}
	return out
}

func candidates(results []itunesResult) []song.Candidate {
	var out []song.Candidate
	for _, r := range results {
		if r.Kind != "song" {
			continue
		}
		out = append(out, song.Candidate{
			AlbumArtist: r.CollectionArtistName,
			Song: song.Song{
				Title:       r.TrackName,
				Artist:      r.ArtistName,
				Album:       r.CollectionName,
				Duration:    time.Duration(r.TrackTimeMillis) * time.Millisecond,
				ReleaseYear: r.ReleaseDate.Year(),
				Sources: []song.Source{{
					Provider:   song.ProviderAppleMusic,
					ExternalID: strconv.FormatInt(r.TrackID, 10),
					Album:      r.CollectionName,
					ArtworkURL: strings.Replace(r.ArtworkURL100, "100x100bb", "600x600bb", 1),
				}},
			},
		})
	}
	return out
}

func (c *ITunes) get(ctx context.Context, path string, query url.Values) ([]itunesResult, error) {
	key := path + "?" + query.Encode()
	if results, ok, err := c.admit(key); ok || err != nil {
		return results, err
	}
	caller := ctx
	ctx, cancel := context.WithTimeout(caller, callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+key, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		if caller.Err() != nil {
			return nil, caller.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, unavailable(err, "Apple's search took too long.")
		}
		return nil, unavailable(err, "Apple's search could not be reached.")
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusForbidden, resp.StatusCode == http.StatusTooManyRequests:
		return nil, unavailable(nil, "Apple's search says there were too many requests; try again in a minute.")
	case resp.StatusCode != http.StatusOK:
		return nil, unavailable(nil, "Apple's search answered with error %d.", resp.StatusCode)
	}
	var answer struct {
		Results []itunesResult `json:"results"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, maxAnswerBytes)).Decode(&answer); err != nil {
		return nil, unavailable(err, "Apple's search sent an answer that could not be read.")
	}
	c.remember(key, answer.Results)
	return answer.Results, nil
}

func unavailable(cause error, format string, args ...any) error {
	return fault.Wrap(fault.SearchUnavailable, "catalog.itunes", cause, format, args...)
}

// admit returns a cached response or records a request against the per-minute rate limit.
func (c *ITunes) admit(key string) ([]itunesResult, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if hit, ok := c.cache[key]; ok && now.Sub(hit.at) < cacheFor {
		return hit.results, true, nil
	}
	for len(c.calls) > 0 && now.Sub(c.calls[0]) >= time.Minute {
		c.calls = c.calls[1:]
	}
	if len(c.calls) >= callsPerMinute {
		wait := time.Minute - now.Sub(c.calls[0])
		return nil, false, unavailable(nil, "%d searches in a minute is Apple's limit; try again in %d seconds.",
			callsPerMinute, int(wait.Seconds())+1)
	}
	c.calls = append(c.calls, now)
	return nil, false, nil
}

func (c *ITunes) remember(key string, results []itunesResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cache) >= cacheSize {
		oldest := ""
		for k, v := range c.cache {
			if oldest == "" || v.at.Before(c.cache[oldest].at) {
				oldest = k
			}
		}
		delete(c.cache, oldest)
	}
	c.cache[key] = cached{results, c.now()}
}
