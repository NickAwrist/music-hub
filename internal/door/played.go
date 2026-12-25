package door

import (
	"log/slog"
	"strings"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/playback"
	"github.com/NickAwrist/music-hub/internal/wire"
)

// Played logs a play request outcome and converts r to a protobuf PlayResponse.
func Played(asked string, r playback.Response) *hubv1.PlayResponse {
	out := wire.Play(r)
	slog.Info("play request", "asked", asked, "outcome", strings.TrimPrefix(out.Outcome.String(), "PLAY_OUTCOME_"),
		"title", out.Song.GetTitle(), "command", r.CommandID, "message", r.Message)
	return out
}
