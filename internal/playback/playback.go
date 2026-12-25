// Package playback dispatches play and transport requests and tracks player state
// through interfaces only.
package playback

import (
	"cmp"
	"context"
	"time"

	"github.com/NickAwrist/music-hub/internal/song"
)

// Outcome classifies the result of a play or control request.
type Outcome int

const (
	OutcomeUnspecified Outcome = iota
	// OutcomePlaying is returned only after a phone confirms the requested song is playing.
	OutcomePlaying
	OutcomeSent
	OutcomeNeedsChoice
	OutcomeNotFound
	OutcomePhoneAsleep
	OutcomeWaitingForAudio
	OutcomeFailed
	OutcomeDone
)

// State represents the reported player state.
type State int

const (
	StateUnspecified State = iota
	StateStopped
	StateLoading
	StatePlaying
	StatePaused
	StateWaitingForAudio
	StateFailed
)

var stateNames = map[State]string{
	StateStopped: "stopped", StateLoading: "loading", StatePlaying: "playing", StatePaused: "paused",
	StateWaitingForAudio: "waiting for audio", StateFailed: "failed",
}

func (s State) String() string { return cmp.Or(stateNames[s], "nothing") }

// Action represents a playback transport action.
type Action int

const (
	ActionUnspecified Action = iota
	ActionPause
	ActionResume
	ActionNext
	ActionPrevious
	ActionStop
)

// Item pairs a song with its selected playback source.
type Item struct {
	Song   song.Song
	Source song.Source
}

// Run is a contiguous slice of items for one rail.
type Run struct {
	ID    string
	Items []Item
	Start int
	After string // Preceding command ID to append after; empty replaces current playback.
}

// Delivery indicates whether a command reached a connected phone.
type Delivery int

const (
	Delivered Delivery = iota + 1
	Asleep
)

// Rail dispatches a playback Run for one provider. Play returns once dispatched;
// confirmation arrives asynchronously via Report and Answer.
type Rail interface {
	Play(ctx context.Context, run Run) (Delivery, error)
}

// Phone sends transport commands and reports connection status.
type Phone interface {
	Control(ctx context.Context, commandID string, action Action) (Delivery, error)
	Status() PhoneStatus
}

// PhoneStatus describes the active phone connection.
type PhoneStatus struct {
	Connected    bool
	Simulated    bool
	AsleepSince  time.Time
	AsleepReason string
}

// Report is a player state update reported by a phone.
type Report struct {
	DeviceID   string
	Simulated  bool
	CommandID  string
	State      State
	ItemIndex  int
	Provider   song.Provider
	ExternalID string
	Title      string
	Artist     string
	Position   time.Duration
	At         time.Time
	Message    string
}

// AnswerKind classifies a phone's command acknowledgment.
type AnswerKind int

const (
	AnswerDone AnswerKind = iota + 1
	AnswerWaiting
	AnswerRefused
)

var answerNames = map[AnswerKind]string{AnswerDone: "done", AnswerWaiting: "waiting for audio", AnswerRefused: "refused"}

func (k AnswerKind) String() string { return answerNames[k] }

// Answer is a phone's reply to a command.
type Answer struct {
	CommandID string
	Kind      AnswerKind
	Message   string
	Simulated bool
}

// NowPlaying combines the last player report with current phone connection status.
type NowPlaying struct {
	State     State
	Song      song.Song
	Provider  song.Provider
	Position  time.Duration
	At        time.Time
	Simulated bool
	Phone     PhoneStatus
}

// Response is the result of a play request.
type Response struct {
	CommandID string
	Outcome   Outcome
	Song      *song.Song
	Choices   []song.Match
	Skipped   []song.Song
	Message   string
	Simulated bool
}

// ControlResponse is the result of a transport control request.
type ControlResponse struct {
	Outcome   Outcome
	Now       NowPlaying
	Message   string
	Simulated bool
}
