// Package rail implements playback rails for supported music providers.
package rail

import (
	"context"

	"github.com/NickAwrist/music-hub/internal/playback"
	"github.com/NickAwrist/music-hub/internal/song"
)

// Phone dispatches playback runs to a connected phone.
type Phone interface {
	Play(ctx context.Context, run playback.Run) (playback.Delivery, error)
}

// AppleMusic plays catalog songs on a phone's Apple Music player.
type AppleMusic struct{ phone Phone }

func (r AppleMusic) Play(ctx context.Context, run playback.Run) (playback.Delivery, error) {
	return r.phone.Play(ctx, run)
}

// All returns the map of active playback rails keyed by provider.
func All(phone Phone) map[song.Provider]playback.Rail {
	return map[song.Provider]playback.Rail{
		song.ProviderAppleMusic: AppleMusic{phone},
	}
}
