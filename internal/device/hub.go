// Package device manages connected phone streams, command dispatch, and state reports.
package device

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/playback"
	"github.com/NickAwrist/music-hub/internal/song"
	"github.com/NickAwrist/music-hub/internal/wire"
)

var (
	errAsleep   = fault.New(fault.PhoneAsleep, "device.ask", "No phone is connected.")
	errNoAnswer = fault.New(fault.PhoneNoAnswer, "device.ask", "The phone did not answer in time.")

	// Why the hub ends a phone's stream.
	errSilent   = fault.New(fault.PhoneStreamEnded, "device.stream", "Nothing was heard from this phone for too long.")
	errReplaced = fault.New(fault.PhoneStreamEnded, "device.stream", "The same phone connected again.")
	errRemoved  = fault.New(fault.Unauthenticated, "device.stream", "This phone was removed. Pair it again to use the hub.")
)

// Config holds connection and command timeout durations.
type Config struct {
	Heartbeat   time.Duration
	Silence     time.Duration // Disconnect threshold with no report from the phone.
	KeepPlay    time.Duration // Retention window for pending play commands while disconnected.
	CommandLife time.Duration
	LibraryWait time.Duration
	OutcomeWait time.Duration
}

func DefaultConfig() Config {
	return Config{
		Heartbeat:   15 * time.Second,
		Silence:     35 * time.Second,
		KeepPlay:    60 * time.Second,
		CommandLife: 15 * time.Second,
		// Below the app's 60-second client timeout.
		LibraryWait: 50 * time.Second,
		OutcomeWait: 5 * time.Second,
	}
}

// Listener receives playback reports and command answers from phones.
type Listener interface {
	Reported(playback.Report)
	Answered(playback.Answer)
}

// Info identifies a phone when it opens a stream.
type Info struct {
	DeviceID  string
	Name      string
	Rails     []song.Provider
	Simulated bool
}

type Hub struct {
	cfg Config

	mu           sync.Mutex
	listener     Listener
	onConnect    func() error
	conns        map[string]*conn
	simulated    map[string]bool
	sequence     int64
	latest       *play
	commands     map[string]*command
	asleepSince  time.Time
	asleepReason string
}

type conn struct {
	Info
	out    chan *hubv1.DeviceCommand
	since  time.Time
	heard  time.Time
	ended  chan struct{}
	reason error
}

// play tracks the most recent unacknowledged play command.
type play struct {
	command  *hubv1.DeviceCommand
	at       time.Time
	deviceID string // Target device ID if already dispatched.
}

type command struct {
	deviceID string
	at       time.Time
	answered bool
	reply    chan *hubv1.ReportResultRequest // Non-nil for library commands only.
}

func NewHub(cfg Config) *Hub {
	return &Hub{
		cfg:       cfg,
		conns:     map[string]*conn{},
		simulated: map[string]bool{},
		commands:  map[string]*command{},
		// Seed with Unix millis so command sequence numbers increase across hub restarts.
		sequence:     time.Now().UnixMilli(),
		asleepSince:  time.Now(),
		asleepReason: "No phone has connected since the hub started.",
	}
}

// Listen registers the playback listener and connect callback. Call before Serve.
func (h *Hub) Listen(l Listener, onConnect func() error) {
	h.listener, h.onConnect = l, onConnect
}

// Serve runs one phone stream until it ends and returns the disconnect error.
func (h *Hub) Serve(ctx context.Context, info Info, write func(*hubv1.ConnectResponse) error) (err error) {
	send := func(m *hubv1.ConnectResponse) error {
		if err := write(m); err != nil {
			return fault.Wrap(fault.PhoneStreamEnded, "device.stream", err, "Lost connection to the phone.")
		}
		return nil
	}
	c := h.connect(info)
	defer func() { h.disconnect(c, err) }()
	beat := func() error {
		return send(&hubv1.ConnectResponse{Event: &hubv1.ConnectResponse_Heartbeat{
			Heartbeat: &hubv1.Heartbeat{SentAt: timestamppb.Now()},
		}})
	}
	if err := beat(); err != nil {
		return err
	}
	fault.Go("phone connected", h.onConnect)

	heartbeat := time.NewTicker(h.cfg.Heartbeat)
	defer heartbeat.Stop()
	listen := time.NewTicker(h.cfg.Silence / 20)
	defer listen.Stop()
	for {
		select {
		case <-ctx.Done():
			return closed(ctx)
		case <-c.ended:
			return c.reason
		case <-listen.C:
			h.mu.Lock()
			if h.silent(c) {
				h.end(c, errSilent)
			}
			h.mu.Unlock()
		case <-heartbeat.C:
			if err := beat(); err != nil {
				return err
			}
		case cmd := <-c.out:
			if err := send(&hubv1.ConnectResponse{Event: &hubv1.ConnectResponse_Command{Command: cmd}}); err != nil {
				return err
			}
		}
	}
}

// closed distinguishes hub shutdown from client disconnect via context.Cause.
func closed(ctx context.Context) error {
	if context.Cause(ctx) != ctx.Err() {
		return fault.Wrap(fault.Canceled, "device.stream", ctx.Err(), "The hub stopped.")
	}
	return fault.Wrap(fault.Canceled, "device.stream", ctx.Err(), "The phone closed the connection.")
}

func (h *Hub) connect(info Info) *conn {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	c := &conn{Info: info, out: make(chan *hubv1.DeviceCommand, 32), since: now, heard: now, ended: make(chan struct{})}
	if old := h.conns[info.DeviceID]; old != nil {
		h.end(old, errReplaced)
	}
	h.conns[info.DeviceID] = c
	h.simulated[info.DeviceID] = info.Simulated

	keptPlay := ""
	// Deliver a recent unacknowledged play (queued while disconnected or lost with this phone's prior stream).
	if p := h.latest; p != nil && h.active() == c && now.Sub(p.at) < h.cfg.KeepPlay && (p.deviceID == "" || p.deviceID == info.DeviceID) {
		fresh := proto.CloneOf(p.command)
		fresh.ExpiresAt = timestamppb.New(now.Add(h.cfg.CommandLife))
		h.push(c, fresh)
		p.deviceID = info.DeviceID
		keptPlay = p.command.Id
	}
	slog.Info("phone stream up", "device", info.DeviceID, "name", info.Name, "simulated", info.Simulated, "kept_play", keptPlay)
	return c
}

func (h *Hub) disconnect(c *conn, reason error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.end(c, reason)
}

// end closes c once. Caller holds mu.
func (h *Hub) end(c *conn, reason error) {
	if h.conns[c.DeviceID] == c {
		delete(h.conns, c.DeviceID)
		c.reason = reason
		close(c.ended)
		h.asleepSince, h.asleepReason = time.Now(), fault.From("device.stream", reason).Message
		slog.Info("phone stream down", "device", c.DeviceID, "reason", h.asleepReason, "lasted", time.Since(c.since).Round(time.Second))
	}
}

// Remove closes any active stream for deviceID and removes its state.
func (h *Hub) Remove(deviceID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.conns[deviceID]; c != nil {
		h.end(c, errRemoved)
	}
	delete(h.simulated, deviceID)
}

func (h *Hub) silent(c *conn) bool { return time.Since(c.heard) >= h.cfg.Silence }

// active returns the preferred connected phone (real before simulated, then most recent). Caller holds mu.
func (h *Hub) active() *conn {
	var best *conn
	for _, c := range h.conns {
		if h.silent(c) {
			// Close silent connections immediately so queued plays are not bound to a dead stream.
			h.end(c, errSilent)
			continue
		}
		if best == nil || best.Simulated && !c.Simulated || best.Simulated == c.Simulated && c.since.After(best.since) {
			best = c
		}
	}
	return best
}

// Status returns the current active phone status.
func (h *Hub) Status() playback.PhoneStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.active()
	if c == nil {
		return playback.PhoneStatus{AsleepSince: h.asleepSince, AsleepReason: h.asleepReason}
	}
	return playback.PhoneStatus{Connected: true, Simulated: c.Simulated}
}

// newCommand allocates a sequenced DeviceCommand. Caller holds mu.
func (h *Hub) newCommand(commandID string) *hubv1.DeviceCommand {
	h.sequence++
	return &hubv1.DeviceCommand{
		Id:        commandID,
		Sequence:  h.sequence,
		ExpiresAt: timestamppb.New(time.Now().Add(h.cfg.CommandLife)),
	}
}

// push enqueues cmd on c or ends c if its outbound buffer is full. Caller holds mu.
func (h *Hub) push(c *conn, cmd *hubv1.DeviceCommand) bool {
	select {
	case c.out <- cmd:
	default:
		h.end(c, errSilent)
		return false
	}
	now := time.Now()
	for commandID, old := range h.commands {
		if now.Sub(old.at) > time.Hour {
			delete(h.commands, commandID)
		}
	}
	h.commands[cmd.Id] = &command{deviceID: c.DeviceID, at: now}
	return true
}

// Play dispatches run to the active phone, or retains it for KeepPlay if disconnected.
func (h *Hub) Play(_ context.Context, run playback.Run) (playback.Delivery, error) {
	items := make([]*hubv1.PlayItem, 0, len(run.Items))
	for _, item := range run.Items {
		items = append(items, &hubv1.PlayItem{Song: wire.Song(item.Song), Source: wire.Source(item.Source)})
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.active()
	if c != nil && len(c.Rails) > 0 && !slices.Contains(c.Rails, run.Items[0].Source.Provider) {
		return 0, fault.New(fault.PhoneUnsupported, "device.play", "This phone can't play songs from %s.", run.Items[0].Source.Provider)
	}
	cmd := h.newCommand(run.ID)
	cmd.Action = &hubv1.DeviceCommand_Play{Play: &hubv1.PlayRun{
		Items: items, StartIndex: int32(run.Start), AfterCommandId: run.After,
	}}
	h.latest = &play{command: cmd, at: time.Now()}
	if c == nil || !h.push(c, cmd) {
		return playback.Asleep, nil
	}
	h.latest.deviceID = c.DeviceID
	return playback.Delivered, nil
}

// Control dispatches a transport action. Pause and Stop also clear any retained play.
func (h *Hub) Control(_ context.Context, commandID string, action playback.Action) (playback.Delivery, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if action == playback.ActionPause || action == playback.ActionStop {
		h.latest = nil
	}
	c := h.active()
	if c == nil {
		return playback.Asleep, nil
	}
	cmd := h.newCommand(commandID)
	cmd.Action = &hubv1.DeviceCommand_Control{Control: &hubv1.ControlPlayer{Action: hubv1.TransportAction(action)}}
	if !h.push(c, cmd) {
		return playback.Asleep, nil
	}
	return playback.Delivered, nil
}

func (h *Hub) ask(ctx context.Context, commandID string, wait time.Duration, fill func(*hubv1.DeviceCommand)) (*hubv1.ReportResultRequest, bool, error) {
	h.mu.Lock()
	c := h.active()
	if c == nil {
		h.mu.Unlock()
		return nil, false, errAsleep
	}
	cmd := h.newCommand(commandID)
	fill(cmd)
	if !h.push(c, cmd) {
		h.mu.Unlock()
		return nil, false, errAsleep
	}
	reply := make(chan *hubv1.ReportResultRequest, 1)
	h.commands[cmd.Id].reply = reply
	h.mu.Unlock()

	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	select {
	case r := <-reply:
		if r.Status != hubv1.CommandStatus_COMMAND_STATUS_DONE {
			return nil, c.Simulated, refusal(r)
		}
		return r, c.Simulated, nil
	case <-c.ended:
		return nil, c.Simulated, errNoAnswer
	case <-deadline.C:
		return nil, c.Simulated, errNoAnswer
	case <-ctx.Done():
		return nil, c.Simulated, ctx.Err()
	}
}
