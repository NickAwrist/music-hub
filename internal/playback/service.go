package playback

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/id"
	"github.com/NickAwrist/music-hub/internal/song"
)

const (
	runLimit = 25
	// ReportWait is the maximum time to wait for a phone playback confirmation.
	ReportWait = 8 * time.Second
	// settle is the wait for a follow-up state report after a transport control completes.
	settle = time.Second
)

// Finder resolves song requests and external IDs.
type Finder interface {
	Resolve(ctx context.Context, r song.Request) (song.Resolution, error)
	BySource(ctx context.Context, p song.Provider, externalID string) (song.Song, error)
}

type Service struct {
	finder Finder
	rails  map[song.Provider]Rail
	phone  Phone
	wait   time.Duration

	// Lock ordering: acquire sending before mu so dispatch order matches session order.
	sending sync.Mutex

	mu      sync.Mutex
	session *session
	last    Report
	heard   *song.Song
	changed chan struct{}
	waiters map[string]chan any // Report or Answer.
}

type session struct {
	runs []Run
	sent int
}

func (s *session) run(commandID string) int {
	if s != nil {
		for i, r := range s.runs[:s.sent] {
			if r.ID == commandID {
				return i
			}
		}
	}
	return -1
}

func New(finder Finder, rails map[song.Provider]Rail, phone Phone, wait time.Duration) *Service {
	return &Service{finder: finder, rails: rails, phone: phone, wait: wait,
		changed: make(chan struct{}), waiters: map[string]chan any{}}
}

// PlaySong resolves r and plays it, or returns choices / not-found without playing.
func (s *Service) PlaySong(ctx context.Context, r song.Request) (Response, error) {
	found, err := s.finder.Resolve(ctx, r)
	switch {
	case err != nil:
		return Response{}, err
	case len(found.Choices) > 0:
		return Response{Outcome: OutcomeNeedsChoice, Choices: found.Choices, Message: "Not sure which song is meant. Nothing was sent."}, nil
	case found.Song == nil:
		return Response{Outcome: OutcomeNotFound, Message: found.NotFoundMessage()}, nil
	}
	return s.PlaySongs(ctx, []song.Song{*found.Song}, 0)
}

// PlaySongs plays songs starting at start, reporting all unplayable songs skipped from start onward.
func (s *Service) PlaySongs(ctx context.Context, songs []song.Song, start int) (Response, error) {
	return s.play(ctx, songs, start, true)
}

// PlayLong plays a large song list starting at start, reporting only
// unplayable songs skipped before the first playable one, or none if nothing is playable.
func (s *Service) PlayLong(ctx context.Context, songs []song.Song, start int) (Response, error) {
	return s.play(ctx, songs, start, false)
}

func (s *Service) play(ctx context.Context, songs []song.Song, start int, nameAll bool) (Response, error) {
	if len(songs) == 0 {
		return Response{}, fault.New(fault.NotReady, "playback.play", "There are no songs to play.")
	}
	if start < 0 || start >= len(songs) {
		return Response{}, fault.New(fault.InvalidRequest, "playback.play", "There is no song %d in a list of %d.", start+1, len(songs))
	}
	var items []Item
	var skipped []song.Song
	first := -1
	for i, candidate := range songs {
		item, ok := s.choose(candidate)
		if !ok {
			if i >= start && (nameAll || first < 0) {
				skipped = append(skipped, candidate)
			}
			continue
		}
		if first < 0 && i >= start {
			first = len(items)
		}
		items = append(items, item)
	}
	if first < 0 {
		if !nameAll {
			skipped = nil
		}
		return Response{Outcome: OutcomeFailed, Skipped: skipped, Message: "Nothing here has a source the hub can play."}, nil
	}

	current, updates, delivery, err := s.begin(ctx, splitRuns(items, first))
	if err != nil {
		return Response{}, err
	}
	response := Response{CommandID: current.ID, Song: &items[first].Song, Skipped: skipped, Simulated: s.phone.Status().Simulated}
	defer s.forget(current.ID)
	if delivery == Asleep {
		response.Outcome = OutcomePhoneAsleep
		response.Message = "No phone is connected. The request is kept for 60 seconds and plays if the phone connects."
		return response, nil
	}
	return s.await(ctx, current, updates, response)
}

func (s *Service) choose(candidate song.Song) (Item, bool) {
	for _, source := range candidate.Sources {
		if s.rails[source.Provider] != nil {
			return Item{Song: candidate, Source: source}, true
		}
	}
	return Item{}, false
}

// splitRuns partitions items into per-rail chunks of at most runLimit, dropping chunks before start.
func splitRuns(items []Item, start int) []Run {
	var runs []Run
	for from := 0; from < len(items); {
		to := from + 1
		for to < len(items) && to-from < runLimit && items[to].Source.Provider == items[from].Source.Provider {
			to++
		}
		if to > start {
			runs = append(runs, Run{ID: id.New("cmd"), Items: items[from:to], Start: max(0, start-from)})
		}
		from = to
	}
	return runs
}

func (s *Service) begin(ctx context.Context, runs []Run) (Run, chan any, Delivery, error) {
	s.sending.Lock()
	defer s.sending.Unlock()
	first := runs[0]
	updates := make(chan any, 32)
	s.mu.Lock()
	s.release("A newer request replaced this one.")
	s.session = &session{runs: runs, sent: 1}
	s.waiters[first.ID] = updates
	s.mu.Unlock()

	delivery, err := s.rails[first.Items[0].Source.Provider].Play(ctx, first)
	if err != nil {
		s.forget(first.ID)
		s.mu.Lock()
		s.session = nil
		s.mu.Unlock()
	}
	return first, updates, delivery, err
}

// release clears the active session and unblocks pending waiters. Caller holds mu.
func (s *Service) release(why string) {
	s.session = nil
	for commandID := range s.waiters {
		s.tell(commandID, Answer{CommandID: commandID, Kind: AnswerRefused, Message: why})
	}
}

func (s *Service) forget(commandID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.waiters, commandID)
}

func (s *Service) tell(commandID string, update any) {
	select {
	case s.waiters[commandID] <- update:
	default:
	}
}

func (s *Service) await(ctx context.Context, run Run, updates <-chan any, response Response) (Response, error) {
	item := run.Items[run.Start]
	deadline := time.NewTimer(s.wait)
	defer deadline.Stop()
	response.Outcome = OutcomeSent
	response.Message = "Sent to the phone, but it hasn't said that it is playing."
	waiting := func(message string) {
		response.Outcome = OutcomeWaitingForAudio
		response.Message = cmp.Or(message, "Another app or call is using audio on the phone.")
	}
	for {
		select {
		case <-ctx.Done():
			return Response{}, ctx.Err()
		case <-deadline.C:
			return response, nil
		case update := <-updates:
			switch u := update.(type) {
			case Report:
				response.Simulated = u.Simulated
				switch {
				case u.State == StatePlaying && u.ItemIndex == run.Start && item.is(u):
					response.Outcome, response.Message = OutcomePlaying, "The phone reports it playing."
					return response, nil
				case u.State == StatePlaying:
					response.Outcome = OutcomeSent
					response.Message = fmt.Sprintf("Sent, but the phone says it is playing something else: %s by %s.", u.Title, u.Artist)
				case u.State == StateWaitingForAudio:
					waiting(u.Message)
				case u.State == StateFailed:
					response.Outcome, response.Message = OutcomeFailed, cmp.Or(u.Message, "The phone could not play it.")
					return response, nil
				}
			case Answer:
				response.Simulated = u.Simulated
				switch u.Kind {
				case AnswerWaiting:
					waiting(u.Message)
				case AnswerRefused:
					response.Outcome, response.Message = OutcomeFailed, u.Message
					return response, nil
				}
			}
		}
	}
}

func (i Item) is(r Report) bool {
	return r.ExternalID == i.Source.ExternalID && (r.Provider == i.Source.Provider || r.Provider == song.ProviderUnspecified)
}

// Control dispatches a transport action and waits for phone confirmation.
func (s *Service) Control(ctx context.Context, action Action) (ControlResponse, error) {
	commandID := id.New("cmd")
	updates := make(chan any, 4)

	s.sending.Lock()
	s.mu.Lock()
	if action == ActionStop {
		s.release("Stopped.")
	}
	s.waiters[commandID] = updates
	changed := s.changed
	s.mu.Unlock()
	delivery, err := s.phone.Control(ctx, commandID, action)
	s.sending.Unlock()
	defer s.forget(commandID)

	response := ControlResponse{Outcome: OutcomeSent, Message: "Sent to the phone, but it hasn't answered.", Simulated: s.phone.Status().Simulated}
	switch {
	case err != nil:
		return ControlResponse{}, err
	case delivery == Asleep:
		response.Outcome, response.Message = OutcomePhoneAsleep, "No phone is connected."
	default:
		if err := s.awaitControl(ctx, updates, changed, &response); err != nil {
			return ControlResponse{}, err
		}
	}
	response.Now = s.Now(ctx)
	return response, nil
}

func (s *Service) awaitControl(ctx context.Context, updates <-chan any, changed <-chan struct{}, response *ControlResponse) error {
	deadline := time.After(s.wait)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline:
			return nil
		case update := <-updates:
			answer, ok := update.(Answer)
			if !ok {
				continue
			}
			response.Simulated = answer.Simulated
			switch answer.Kind {
			case AnswerRefused:
				response.Outcome, response.Message = OutcomeFailed, answer.Message
				return nil
			case AnswerWaiting:
				response.Outcome, response.Message = OutcomeWaitingForAudio, cmp.Or(answer.Message, "Another app or call is using audio on the phone.")
			case AnswerDone:
				response.Outcome, response.Message = OutcomeDone, cmp.Or(answer.Message, "The phone did it.")
				select {
				case <-changed:
				case <-time.After(min(settle, s.wait)):
				case <-ctx.Done():
				}
				return nil
			}
		}
	}
}

// Reported processes an incoming player state report and queues subsequent playlist runs.
func (s *Service) Reported(r Report) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.DeviceID == s.last.DeviceID && r.At.Before(s.last.At) {
		return // Ignore out-of-order reports.
	}
	newSong := r.ExternalID != s.last.ExternalID || r.Provider != s.last.Provider || r.Title != s.last.Title
	if newSong {
		s.heard = nil
	}
	if newSong || r.State != s.last.State || r.CommandID != s.last.CommandID || r.DeviceID != s.last.DeviceID {
		slog.Info("phone state", "device", r.DeviceID, "state", r.State, "title", r.Title, "artist", r.Artist,
			"position", r.Position.Round(time.Second), "command", r.CommandID, "message", r.Message)
	}
	s.last = r
	close(s.changed)
	s.changed = make(chan struct{})
	s.tell(r.CommandID, r)

	if r.State != StatePlaying {
		return
	}
	if r.CommandID == "" {
		s.session = nil // User started playback directly on the phone.
		return
	}
	i := s.session.run(r.CommandID)
	if i < 0 {
		return
	}
	run := s.session.runs[i]
	if r.ItemIndex >= 0 && r.ItemIndex < len(run.Items) && run.Items[r.ItemIndex].is(r) {
		s.heard = &run.Items[r.ItemIndex].Song
	}
	if r.ItemIndex >= len(run.Items)-1 && s.session.sent == i+1 && s.session.sent < len(s.session.runs) {
		current, next := s.session, s.session.sent
		fault.Go("playback.advance", func() error { return s.advance(current, next) })
	}
}

func (s *Service) advance(current *session, next int) (failed error) {
	s.sending.Lock()
	defer s.sending.Unlock()
	after := ""
	for i := next; i < len(current.runs); i++ {
		s.mu.Lock()
		stale := s.session != current || current.sent != i
		if !stale {
			current.sent = i + 1
			if after == "" {
				after = current.runs[i-1].ID
			}
		}
		run := current.runs[i]
		s.mu.Unlock()
		if stale {
			return failed
		}
		run.After = after
		_, err := s.rails[run.Items[0].Source.Provider].Play(context.Background(), run)
		if err == nil {
			return failed
		}
		failed = errors.Join(failed, err)
	}
	return failed
}

// Answered delivers a phone command acknowledgment to any active waiter.
func (s *Service) Answered(a Answer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiters[a.CommandID] == nil { // Unawaited reply, such as a deferred play after reconnect.
		slog.Info("phone answered", "command", a.CommandID, "answer", a.Kind, "message", a.Message)
	}
	s.tell(a.CommandID, a)
}

// Now returns the latest player report enriched with hub song metadata and current phone status.
func (s *Service) Now(ctx context.Context) NowPlaying {
	s.mu.Lock()
	r, heard := s.last, s.heard
	s.mu.Unlock()
	now := NowPlaying{State: r.State, Provider: r.Provider, Position: r.Position, At: r.At,
		Simulated: r.Simulated, Phone: s.phone.Status()}
	switch {
	case heard != nil:
		now.Song = *heard
	case r.ExternalID != "":
		found, err := s.finder.BySource(ctx, r.Provider, r.ExternalID)
		if err != nil {
			if !errors.Is(err, fault.NotFound) {
				fault.Handle("playback.now", err)
			}
			found = song.Song{Title: r.Title, Artist: r.Artist}
		}
		now.Song = found
		s.mu.Lock()
		if err == nil && s.last.ExternalID == r.ExternalID && s.last.Provider == r.Provider {
			s.heard = &found
		}
		s.mu.Unlock()
	default:
		now.Song = song.Song{Title: r.Title, Artist: r.Artist}
	}
	return now
}

// Wanted appends the currently playing song to named when nowPlaying is true.
func (s *Service) Wanted(ctx context.Context, named []song.Request, nowPlaying bool) ([]song.Request, error) {
	if nowPlaying {
		now := s.Now(ctx)
		current := now.State == StatePlaying || now.State == StatePaused
		if !now.Phone.Connected || !current {
			return nil, fault.New(fault.NotReady, "playback.wanted", "Nothing is playing now.")
		}
		if now.Song.ID == "" {
			return nil, fault.New(fault.NotReady, "playback.wanted", "The hub doesn't know the song that is playing now.")
		}
		named = append(named, song.Request{ID: now.Song.ID})
	}
	if len(named) == 0 {
		return nil, fault.New(fault.InvalidRequest, "playback.wanted", "Name at least one song.")
	}
	return named, nil
}
