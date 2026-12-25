package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/config"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/wire"
)

// Exit codes. Zero means the requested operation succeeded on a real phone.
const (
	exitFailed        = 1
	exitUsage         = 2
	exitNeedsChoice   = 3
	exitNotFound      = 4
	exitPhoneAsleep   = 5
	exitUnconfirmed   = 6
	exitWaitingAudio  = 7
	exitStandIn       = 8
	exitCodesHelpText = `Exit codes: 0 done, 1 failed, 2 wrong usage, 3 ambiguous, 4 not found,
5 phone asleep, 6 sent but unconfirmed, 7 waiting for audio,
8 handled by stand-in phone (no audio).`
)

var outcomeExits = map[hubv1.PlayOutcome]int{
	hubv1.PlayOutcome_PLAY_OUTCOME_UNSPECIFIED:       exitFailed,
	hubv1.PlayOutcome_PLAY_OUTCOME_PLAYING:           0,
	hubv1.PlayOutcome_PLAY_OUTCOME_DONE:              0,
	hubv1.PlayOutcome_PLAY_OUTCOME_SENT:              exitUnconfirmed,
	hubv1.PlayOutcome_PLAY_OUTCOME_NEEDS_CHOICE:      exitNeedsChoice,
	hubv1.PlayOutcome_PLAY_OUTCOME_NOT_FOUND:         exitNotFound,
	hubv1.PlayOutcome_PLAY_OUTCOME_PHONE_ASLEEP:      exitPhoneAsleep,
	hubv1.PlayOutcome_PLAY_OUTCOME_WAITING_FOR_AUDIO: exitWaitingAudio,
	hubv1.PlayOutcome_PLAY_OUTCOME_FAILED:            exitFailed,
}

var reasonExits = map[fault.Reason]int{
	fault.Internal:            exitFailed,
	fault.Canceled:            exitFailed,
	fault.Timeout:             exitUnconfirmed,
	fault.InvalidRequest:      exitUsage,
	fault.NotFound:            exitNotFound,
	fault.Ambiguous:           exitNeedsChoice,
	fault.AlreadyExists:       exitFailed,
	fault.NotReady:            exitFailed,
	fault.Unauthenticated:     exitFailed,
	fault.Forbidden:           exitFailed,
	fault.PairingCodeRejected: exitFailed,
	fault.TooManyTries:        exitFailed,
	fault.PhoneAsleep:         exitPhoneAsleep,
	fault.PhoneNoAnswer:       exitUnconfirmed,
	fault.PhoneRefused:        exitFailed,
	fault.PhoneUnsupported:    exitFailed,
	fault.PhoneStreamEnded:    exitFailed,
	fault.SearchUnavailable:   exitFailed,
	fault.HubUnreachable:      exitFailed,
}

func reasonExit(r fault.Reason) int {
	if code, ok := reasonExits[r]; ok {
		return code
	}
	return exitFailed
}

// answered carries a non-zero exit code for a response already written to output.
type answered struct{ code int }

func (a answered) Error() string { return fmt.Sprintf("answered with exit code %d", a.code) }

func exitWith(code int) error {
	if code == 0 {
		return nil
	}
	return answered{code}
}

func outcomeExit(o hubv1.PlayOutcome, simulated bool) error {
	code, ok := outcomeExits[o]
	switch {
	case !ok:
		code = exitFailed
	case code == 0 && simulated:
		code = exitStandIn
	}
	return exitWith(code)
}

func misuse(format string, args ...any) error {
	return fault.New(fault.InvalidRequest, "hub", "%s\nRun `hub help` for the commands.", fmt.Sprintf(format, args...))
}

// finish prints any unprinted error as JSON or plain text and returns the exit code.
func (a *app) finish(ctx context.Context, err error, errOut io.Writer) int {
	var answer answered
	switch {
	case err == nil:
		return 0
	case errors.As(err, &answer):
		return answer.code
	}
	var known *fault.Error
	if ctx.Err() != nil && !errors.As(err, &known) {
		err = ctx.Err() // Report Ctrl-C cancellation instead of the interrupted call's error.
	}
	f := wire.Fault(config.HubURL(), err)
	code := reasonExit(f.Reason)
	if !a.json {
		fmt.Fprintln(errOut, f.Message)
		return code
	}
	encoder := json.NewEncoder(a.out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(struct {
		wire.Failure
		Exit int `json:"exit"`
	}{wire.NewFailure(f), code}); err != nil {
		return exitFailed
	}
	return code
}
