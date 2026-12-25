package device

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/id"
	"github.com/NickAwrist/music-hub/internal/playlist"
	"github.com/NickAwrist/music-hub/internal/song"
	"github.com/NickAwrist/music-hub/internal/wire"
)

// Library dispatches phone music-library commands through Hub.
type Library struct{ hub *Hub }

func NewLibrary(h *Hub) Library { return Library{h} }

func (Library) Provider() song.Provider { return song.ProviderAppleMusic }

func (Library) WhyNot(doing string, link playlist.Link) string {
	if link.CreatedByApp {
		return fmt.Sprintf("The hub can't do this in %q on %s yet, so that copy stays as it is.", link.ExternalName, link.Provider)
	}
	return fmt.Sprintf("Apple doesn't allow %s a playlist this app didn't make, so %q on %s stays as it is.", doing, link.ExternalName, link.Provider)
}

func (l Library) Playlists(ctx context.Context) ([]playlist.LibraryPlaylist, error) {
	r, _, err := l.hub.ask(ctx, id.New("cmd"), l.hub.cfg.LibraryWait, func(c *hubv1.DeviceCommand) {
		c.Action = &hubv1.DeviceCommand_ListLibrary{ListLibrary: &hubv1.ListLibrary{}}
	})
	if err != nil {
		return nil, err
	}
	var out []playlist.LibraryPlaylist
	for _, p := range r.GetLibraryPlaylists().GetPlaylists() {
		out = append(out, libraryPlaylist(p))
	}
	return out, nil
}

func (l Library) Read(ctx context.Context, externalID string) (playlist.Contents, error) {
	return l.contents(ctx, id.New("cmd"), l.hub.cfg.LibraryWait, func(c *hubv1.DeviceCommand) {
		c.Action = &hubv1.DeviceCommand_ReadLibraryPlaylist{ReadLibraryPlaylist: &hubv1.ReadLibraryPlaylist{ExternalId: externalID}}
	})
}

func (l Library) Create(ctx context.Context, commandID, name string) (playlist.Contents, error) {
	return l.contents(ctx, commandID, l.hub.cfg.LibraryWait, func(c *hubv1.DeviceCommand) {
		c.Action = &hubv1.DeviceCommand_CreateLibraryPlaylist{CreateLibraryPlaylist: &hubv1.CreateLibraryPlaylist{Name: name}}
	})
}

func (l Library) Add(ctx context.Context, commandID, externalID string, externalIDs []string) (playlist.Contents, error) {
	return l.contents(ctx, commandID, l.hub.cfg.LibraryWait, func(c *hubv1.DeviceCommand) {
		c.Action = &hubv1.DeviceCommand_AddToLibraryPlaylist{AddToLibraryPlaylist: &hubv1.AddToLibraryPlaylist{ExternalId: externalID, CatalogIds: externalIDs}}
	})
}

// Outcome probes a previous command by resending its ID with an expired timestamp.
// Phones replay cached results for completed commands, wait for in-flight ones, or return EXPIRED.
func (l Library) Outcome(ctx context.Context, commandID string) (playlist.Contents, error) {
	return l.contents(ctx, commandID, l.hub.cfg.OutcomeWait, func(c *hubv1.DeviceCommand) {
		c.ExpiresAt = timestamppb.New(time.Unix(0, 0))
	})
}

func (l Library) contents(ctx context.Context, commandID string, wait time.Duration, fill func(*hubv1.DeviceCommand)) (playlist.Contents, error) {
	r, simulated, err := l.hub.ask(ctx, commandID, wait, fill)
	if err != nil {
		return playlist.Contents{}, err
	}
	read := r.GetPlaylistContents()
	out := playlist.Contents{Playlist: libraryPlaylist(read.GetPlaylist()), Complete: read.GetComplete(), Simulated: simulated}
	for _, s := range read.GetSongs() {
		out.Songs = append(out.Songs, wire.LibrarySong(s))
	}
	return out, nil
}

func libraryPlaylist(p *hubv1.LibraryPlaylist) playlist.LibraryPlaylist {
	return playlist.LibraryPlaylist{ExternalID: p.GetExternalId(), Name: p.GetName(), Songs: int(p.GetSongCount())}
}
