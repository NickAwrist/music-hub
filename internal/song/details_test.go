package song

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/NickAwrist/music-hub/internal/fault"
)

// attic stubs DetailCatalog and DetailRepository for Details tests; external ID "7" is omitted.
type attic struct {
	sync.Mutex
	bare  []string
	found map[string]Song
	calls []time.Time
	down  bool
}

func (a *attic) Provider() Provider { return ProviderAppleMusic }

func (a *attic) LookupAll(_ context.Context, ids []string) ([]Candidate, error) {
	a.Lock()
	defer a.Unlock()
	a.calls = append(a.calls, time.Now())
	if a.down {
		return nil, fault.New(fault.SearchUnavailable, "test", "Down.")
	}
	var out []Candidate
	for _, id := range ids {
		if id != "7" {
			out = append(out, Candidate{AlbumArtist: "Composer", Song: Song{Artist: "Players", Sources: []Source{{Provider: ProviderAppleMusic, ExternalID: id}}}})
		}
	}
	return out, nil
}

func (a *attic) Undetailed(_ context.Context, _ Provider, limit int) ([]string, error) {
	a.Lock()
	defer a.Unlock()
	return a.bare[:min(limit, len(a.bare))], nil
}

func (a *attic) SaveDetails(_ context.Context, _ Provider, ids []string, found []Song) error {
	a.Lock()
	defer a.Unlock()
	a.bare = a.bare[len(ids):]
	for _, s := range found {
		a.found[s.ExternalID(ProviderAppleMusic)] = s
	}
	return nil
}

func TestDetailsAreFilledInSlowly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &attic{found: map[string]Song{}, down: true}
		d := NewDetails(a, a)
		ctx, cancel := context.WithCancel(t.Context())
		go func() { _ = d.Run(ctx) }()
		synctest.Wait()
		if len(a.calls) != 0 {
			t.Fatal("asked about nothing")
		}
		a.Lock()
		for i := range 350 {
			a.bare = append(a.bare, strconv.Itoa(i))
		}
		a.Unlock()
		d.Wake()
		d.Wake() // doesn't block
		time.Sleep(4 * time.Minute)
		synctest.Wait()
		if len(a.calls) != 3 { // at 0, 1 and 3 minutes
			t.Errorf("%d calls while the catalog was down", len(a.calls))
		}
		a.Lock()
		a.down, a.calls = false, nil
		a.Unlock()
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if len(a.calls) != 4 || len(a.found) != 349 || len(a.bare) != 0 {
			t.Errorf("%d calls, %d found, %d left", len(a.calls), len(a.found), len(a.bare))
		}
		if gap := a.calls[1].Sub(a.calls[0]); gap < detailPause {
			t.Errorf("only %v between calls", gap)
		}
		if got := a.found["1"].Artist; got != "Composer, Players" {
			t.Errorf("artist is %q", got)
		}
		cancel()
	})
}
