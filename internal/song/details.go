package song

import (
	"context"
	"time"

	"github.com/NickAwrist/music-hub/internal/fault"
)

const (
	detailBatch    = 100
	detailPause    = 10 * time.Second // Leaves most of Apple's rate limit to user searches.
	detailRetry    = time.Minute
	detailRetryMax = time.Hour
)

// DetailCatalog batch-looks up catalog metadata by external ID.
type DetailCatalog interface {
	Provider() Provider
	// LookupAll returns known songs (streamable or not) in arbitrary order.
	LookupAll(ctx context.Context, externalIDs []string) ([]Candidate, error)
}

// DetailRepository tracks songs needing catalog metadata backfill.
type DetailRepository interface {
	Undetailed(ctx context.Context, p Provider, limit int) ([]string, error)
	// SaveDetails merges found metadata and marks all externalIDs as checked.
	SaveDetails(ctx context.Context, p Provider, externalIDs []string, found []Song) error
}

// Details backfills artwork and album metadata for imported songs in the background.
type Details struct {
	catalog DetailCatalog
	songs   DetailRepository
	wake    chan struct{}
}

func NewDetails(catalog DetailCatalog, songs DetailRepository) *Details {
	return &Details{catalog: catalog, songs: songs, wake: make(chan struct{}, 1)}
}

// Wake signals Details that new songs are ready for lookup without blocking.
func (d *Details) Wake() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Run processes batches until ctx is canceled.
func (d *Details) Run(ctx context.Context) error {
	retry := detailRetry
	for {
		more, err := d.next(ctx)
		if ctx.Err() != nil {
			return nil
		}
		var pause <-chan time.Time
		wake := d.wake
		switch {
		case err != nil:
			fault.Handle("song.details", err)
			pause, wake = time.After(retry), nil
			retry = min(2*retry, detailRetryMax)
		case more:
			pause, wake = time.After(detailPause), nil
			retry = detailRetry
		}
		select {
		case <-ctx.Done():
			return nil
		case <-pause:
		case <-wake:
		}
	}
}

func (d *Details) next(ctx context.Context) (more bool, err error) {
	ids, err := d.songs.Undetailed(ctx, d.catalog.Provider(), detailBatch)
	if err != nil || len(ids) == 0 {
		return false, err
	}
	candidates, err := d.catalog.LookupAll(ctx, ids)
	if err != nil {
		return false, err
	}
	found := make([]Song, len(candidates))
	for i, c := range candidates {
		found[i] = c.credited()
	}
	return true, d.songs.SaveDetails(ctx, d.catalog.Provider(), ids, found)
}
