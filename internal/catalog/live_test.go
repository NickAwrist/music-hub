//go:build live

package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/NickAwrist/music-hub/internal/song"
)

// recorder rate-limits live iTunes requests and optionally writes trimmed responses to testdata.
type recorder struct {
	t    *testing.T
	save bool
}

func (r recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	time.Sleep(time.Minute / callsPerMinute)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil || !r.save || resp.StatusCode != http.StatusOK {
		return resp, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	trimmed, err := trim(body)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(fixturePath(req.URL), trimmed, 0o644); err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

// trim strips unused fields from iTunes responses and formats one result per line.
func trim(body []byte) ([]byte, error) {
	var answer struct {
		Results []itunesResult `json:"results"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, err
	}
	lines := make([][]byte, len(answer.Results))
	for i, r := range answer.Results {
		r.ArtworkURL100, r.ReleaseDate = "", time.Time{}
		line, err := json.Marshal(r)
		if err != nil {
			return nil, err
		}
		lines[i] = line
	}
	return fmt.Appendf(nil, "{\"results\": [\n%s\n]}\n", bytes.Join(lines, []byte(",\n"))), nil
}

// TestLiveFinder runs the same table against Apple's service. RECORD=1 also
// saves the answers for the offline test.
func TestLiveFinder(t *testing.T) {
	client := &http.Client{Transport: recorder{t, os.Getenv("RECORD") != ""}}
	finder := song.NewFinder(NewITunes(client, ITunesURL), memory{})
	for _, w := range songs {
		t.Run(w.name, func(t *testing.T) { check(t, finder, w) })
	}
}
