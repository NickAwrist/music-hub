package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/client"
)

var errDropped = errors.New("dropped the stream on purpose")

// phone simulates playback state on a single goroutine.
type phone struct {
	id         identity
	hub        client.Client
	library    *library
	misbehave  string
	songLength time.Duration

	dropped  bool
	handled  map[string]*hubv1.ReportResultRequest
	lastPlay int64

	queue   []track
	current int
	state   hubv1.PlayerState
	started time.Time
	played  time.Duration // Elapsed duration before started.
}

type track struct {
	commandID string
	index     int32
	item      *hubv1.PlayItem
}

func (p *phone) connect(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := p.hub.Connect(ctx, connect.NewRequest(&hubv1.ConnectRequest{
		DeviceId: p.id.ID, DeviceName: "Stand-in phone", Simulated: true,
		Rails: []hubv1.Provider{hubv1.Provider_PROVIDER_APPLE_MUSIC},
	}))
	if err != nil {
		return err
	}
	defer stream.Close()
	events := make(chan *hubv1.ConnectResponse)
	go func() {
		defer close(events)
		for stream.Receive() {
			select {
			case events <- stream.Msg():
			case <-ctx.Done():
				return
			}
		}
	}()
	for {
		select {
		case event, open := <-events:
			if !open {
				return stream.Err()
			}
			switch e := event.Event.(type) {
			case *hubv1.ConnectResponse_Heartbeat:
				p.report(ctx)
			case *hubv1.ConnectResponse_Command:
				if err := p.receive(ctx, e.Command); err != nil {
					return err
				}
			}
		case <-p.songEnds():
			p.step(ctx, 1)
		}
	}
}

func (p *phone) receive(ctx context.Context, c *hubv1.DeviceCommand) error {
	slog.Info("command", "id", c.Id, "sequence", c.Sequence, "action", fmt.Sprintf("%T", c.Action))
	switch p.misbehave {
	case "drop":
		if !p.dropped {
			p.dropped = true
			return errDropped
		}
	case "late":
		time.Sleep(time.Until(c.ExpiresAt.AsTime()) + 100*time.Millisecond)
	case "twice":
		p.answer(ctx, p.handle(ctx, c))
	}
	answer := p.handle(ctx, c)
	if p.misbehave == "mute" && c.GetReadLibraryPlaylist() == nil && c.GetListLibrary() == nil {
		return nil
	}
	p.answer(ctx, answer)
	return nil
}

func (p *phone) answer(ctx context.Context, r *hubv1.ReportResultRequest) {
	if _, err := p.hub.ReportResult(ctx, connect.NewRequest(r)); err != nil {
		slog.Warn("could not answer", "error", err)
	}
}

// handle executes a command once and returns the cached result on duplicates.
func (p *phone) handle(ctx context.Context, c *hubv1.DeviceCommand) *hubv1.ReportResultRequest {
	if before := p.handled[c.Id]; before != nil {
		return before
	}
	r := &hubv1.ReportResultRequest{DeviceId: p.id.ID, CommandId: c.Id}
	switch {
	case time.Now().After(c.ExpiresAt.AsTime()):
		r.Status = hubv1.CommandStatus_COMMAND_STATUS_EXPIRED
	case p.misbehave == "fail":
		r.Status, r.Message = hubv1.CommandStatus_COMMAND_STATUS_FAILED, "The stand-in phone was told to fail."
	default:
		r.Status = p.do(ctx, c, r)
	}
	if p.handled == nil {
		p.handled = map[string]*hubv1.ReportResultRequest{}
	}
	p.handled[c.Id] = r
	return r
}

func (p *phone) do(ctx context.Context, c *hubv1.DeviceCommand, r *hubv1.ReportResultRequest) hubv1.CommandStatus {
	switch a := c.Action.(type) {
	case *hubv1.DeviceCommand_Play:
		return p.play(ctx, c, a.Play)
	case *hubv1.DeviceCommand_Control:
		return p.press(ctx, a.Control.Action)
	}
	if err := p.library.reload(); err != nil {
		slog.Error("library", "error", err)
		return hubv1.CommandStatus_COMMAND_STATUS_FAILED
	}
	var list *libraryPlaylist
	switch a := c.Action.(type) {
	case *hubv1.DeviceCommand_ListLibrary:
		all := &hubv1.LibraryPlaylists{}
		for i := range p.library.Playlists {
			all.Playlists = append(all.Playlists, p.library.Playlists[i].message())
		}
		r.Payload = &hubv1.ReportResultRequest_LibraryPlaylists{LibraryPlaylists: all}
		return hubv1.CommandStatus_COMMAND_STATUS_DONE
	case *hubv1.DeviceCommand_ReadLibraryPlaylist:
		list = p.library.find(a.ReadLibraryPlaylist.ExternalId)
	case *hubv1.DeviceCommand_CreateLibraryPlaylist:
		list = p.library.create(a.CreateLibraryPlaylist.Name)
		list.add(a.CreateLibraryPlaylist.CatalogIds)
	case *hubv1.DeviceCommand_AddToLibraryPlaylist:
		if list = p.library.find(a.AddToLibraryPlaylist.ExternalId); list != nil {
			list.add(a.AddToLibraryPlaylist.CatalogIds)
		}
	}
	if list == nil {
		return hubv1.CommandStatus_COMMAND_STATUS_UNAVAILABLE
	}
	if err := p.library.save(); err != nil {
		slog.Error("library", "error", err)
		return hubv1.CommandStatus_COMMAND_STATUS_FAILED
	}
	r.Payload = &hubv1.ReportResultRequest_PlaylistContents{PlaylistContents: list.contents(p.misbehave == "partial")}
	return hubv1.CommandStatus_COMMAND_STATUS_DONE
}

func (p *phone) play(ctx context.Context, c *hubv1.DeviceCommand, run *hubv1.PlayRun) hubv1.CommandStatus {
	if c.Sequence < p.lastPlay {
		return hubv1.CommandStatus_COMMAND_STATUS_SUPERSEDED
	}
	p.lastPlay = c.Sequence
	var tracks []track
	for i, item := range run.Items {
		tracks = append(tracks, track{c.Id, int32(i), item})
	}
	if run.AfterCommandId != "" {
		if len(p.queue) == 0 || p.queue[len(p.queue)-1].commandID != run.AfterCommandId {
			return hubv1.CommandStatus_COMMAND_STATUS_SUPERSEDED
		}
		p.queue = append(p.queue, tracks...)
		return hubv1.CommandStatus_COMMAND_STATUS_DONE
	}
	p.queue, p.current = tracks, int(run.StartIndex)
	if p.misbehave == "hold" {
		p.set(ctx, hubv1.PlayerState_PLAYER_STATE_WAITING_FOR_AUDIO)
		return hubv1.CommandStatus_COMMAND_STATUS_WAITING_FOR_AUDIO
	}
	p.set(ctx, hubv1.PlayerState_PLAYER_STATE_LOADING)
	p.played = 0
	p.set(ctx, hubv1.PlayerState_PLAYER_STATE_PLAYING)
	return hubv1.CommandStatus_COMMAND_STATUS_DONE
}

func (p *phone) press(ctx context.Context, action hubv1.TransportAction) hubv1.CommandStatus {
	if len(p.queue) == 0 {
		return hubv1.CommandStatus_COMMAND_STATUS_UNAVAILABLE
	}
	switch action {
	case hubv1.TransportAction_TRANSPORT_ACTION_PAUSE:
		p.set(ctx, hubv1.PlayerState_PLAYER_STATE_PAUSED)
	case hubv1.TransportAction_TRANSPORT_ACTION_RESUME:
		p.set(ctx, hubv1.PlayerState_PLAYER_STATE_PLAYING)
	case hubv1.TransportAction_TRANSPORT_ACTION_NEXT:
		p.step(ctx, 1)
	case hubv1.TransportAction_TRANSPORT_ACTION_PREVIOUS:
		p.step(ctx, -1)
	case hubv1.TransportAction_TRANSPORT_ACTION_STOP:
		p.set(ctx, hubv1.PlayerState_PLAYER_STATE_STOPPED)
		p.queue = nil
	}
	return hubv1.CommandStatus_COMMAND_STATUS_DONE
}

func (p *phone) step(ctx context.Context, by int) {
	p.played = 0
	if p.current+by >= len(p.queue) {
		p.set(ctx, hubv1.PlayerState_PLAYER_STATE_STOPPED)
		return
	}
	p.current = max(0, p.current+by)
	p.set(ctx, hubv1.PlayerState_PLAYER_STATE_PLAYING)
}

func (p *phone) set(ctx context.Context, state hubv1.PlayerState) {
	if p.state == hubv1.PlayerState_PLAYER_STATE_PLAYING && state == hubv1.PlayerState_PLAYER_STATE_PAUSED {
		p.played = p.position()
	}
	p.state, p.started = state, time.Now()
	p.report(ctx)
}

func (p *phone) position() time.Duration {
	if p.state == hubv1.PlayerState_PLAYER_STATE_PLAYING {
		return p.played + time.Since(p.started)
	}
	return p.played
}

func (p *phone) songEnds() <-chan time.Time {
	if p.state != hubv1.PlayerState_PLAYER_STATE_PLAYING || p.current >= len(p.queue) {
		return nil
	}
	length := cmp.Or(p.songLength, time.Duration(p.queue[p.current].item.Song.DurationMs)*time.Millisecond, 3*time.Minute)
	return time.After(length - p.position())
}

func (p *phone) report(ctx context.Context) {
	r := &hubv1.ReportPlaybackRequest{
		DeviceId:   p.id.ID,
		State:      cmp.Or(p.state, hubv1.PlayerState_PLAYER_STATE_STOPPED),
		PositionMs: p.position().Milliseconds(),
		ObservedAt: timestamppb.Now(),
	}
	if p.current < len(p.queue) {
		t := p.queue[p.current]
		r.CommandId, r.ItemIndex = t.commandID, t.index
		r.ExternalId, r.Provider = t.item.Source.ExternalId, t.item.Source.Provider
		r.Title, r.Artist = t.item.Song.Title, t.item.Song.Artist
	}
	if _, err := p.hub.ReportPlayback(ctx, connect.NewRequest(r)); err != nil {
		slog.Warn("could not report", "error", err)
	}
}
