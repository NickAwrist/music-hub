package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/wire"
)

// Verify every ErrorReason and PlayOutcome maps to its documented exit code.
func TestExitCodes(t *testing.T) {
	reasons := map[string]int{
		"INTERNAL": 1, "CANCELED": 1, "TIMEOUT": 6, "INVALID_REQUEST": 2, "NOT_FOUND": 4,
		"AMBIGUOUS": 3, "ALREADY_EXISTS": 1, "NOT_READY": 1, "UNAUTHENTICATED": 1, "FORBIDDEN": 1,
		"PAIRING_CODE_REJECTED": 1, "TOO_MANY_TRIES": 1, "PHONE_ASLEEP": 5, "PHONE_NO_ANSWER": 6,
		"PHONE_REFUSED": 1, "PHONE_UNSUPPORTED": 1, "PHONE_STREAM_ENDED": 1,
		"SEARCH_UNAVAILABLE": 1, "HUB_UNREACHABLE": 1,
	}
	for number, name := range hubv1.ErrorReason_name {
		if number == 0 {
			continue
		}
		r := fault.Reason(number)
		want, listed := reasons[r.String()]
		if _, mapped := reasonExits[r]; !listed || !mapped {
			t.Errorf("%s has no exit code of its own", name)
			continue
		}
		var out, errOut bytes.Buffer
		sent := wire.Error(fault.New(r, "op", "A <sentence>."))
		if got := (&app{out: &out}).finish(t.Context(), sent, &errOut); got != want || errOut.String() != "A <sentence>.\n" || out.Len() > 0 {
			t.Errorf("%s: exit %d, said %q and %q", name, got, &out, &errOut)
		}
		errOut.Reset()
		if got := (&app{out: &out, json: true}).finish(t.Context(), sent, &errOut); got != want || errOut.Len() > 0 {
			t.Errorf("%s as JSON: exit %d, said %q", name, got, &errOut)
		}
		var printed struct {
			Error, Reason string
			Retryable     bool
			Exit          int
		}
		if err := json.Unmarshal(out.Bytes(), &printed); err != nil || printed.Error != "A <sentence>." || printed.Reason != name || printed.Exit != want ||
			printed.Retryable != fault.New(r, "", "").Retryable() {
			t.Errorf("%s printed %s (%v)", name, &out, err)
		}
	}

	outcomes := map[string][2]int{ // on a real phone, on the stand-in
		"UNSPECIFIED": {1, 1}, "PLAYING": {0, 8}, "DONE": {0, 8}, "SENT": {6, 6}, "NEEDS_CHOICE": {3, 3},
		"NOT_FOUND": {4, 4}, "PHONE_ASLEEP": {5, 5}, "WAITING_FOR_AUDIO": {7, 7}, "FAILED": {1, 1},
	}
	for number, name := range hubv1.PlayOutcome_name {
		want, listed := outcomes[name[len("PLAY_OUTCOME_"):]]
		if !listed {
			t.Errorf("%s has no exit code of its own", name)
		}
		for i, simulated := range []bool{false, true} {
			var out bytes.Buffer
			err := outcomeExit(hubv1.PlayOutcome(number), simulated)
			if got := (&app{out: &out}).finish(t.Context(), err, &out); got != want[i] || out.Len() > 0 {
				t.Errorf("%s, stand-in %v: exit %d, said %q", name, simulated, got, &out)
			}
		}
	}

	var errOut bytes.Buffer
	if got := (&app{}).finish(t.Context(), errors.New("disk full"), &errOut); got != 1 || errOut.String() != "That failed: disk full.\n" {
		t.Errorf("exit %d, said %q", got, &errOut)
	}
}
