package fault

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func logged(t *testing.T) *bytes.Buffer {
	var out bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	return &out
}

func TestHandle(t *testing.T) {
	cause := errors.New("disk full")
	for name, tc := range map[string]struct {
		err    error
		reason Reason
		says   string
	}{
		"a fault, wrapped": {fmt.Errorf("playlist p1: %w", New(NotFound, "store.song", "There is no such song.")), NotFound, "There is no such song."},
		"the outermost":    {Wrap(Unauthenticated, "auth", New(NotFound, "store", "No device."), "Pair it again."), Unauthenticated, "Pair it again."},
		"cancelled":        {fmt.Errorf("query: %w", context.Canceled), Canceled, "The request was cancelled."},
		"too late":         {fmt.Errorf("query: %w", context.DeadlineExceeded), Timeout, "The request ran out of time."},
		"unexpected":       {fmt.Errorf("save: %w", cause), Internal, "Something went wrong in the hub; its log says what."},
	} {
		t.Run(name, func(t *testing.T) {
			log := logged(t)
			f := Handle("test", tc.err)
			if f.Reason != tc.reason || f.Message != tc.says {
				t.Errorf("%v %q", f.Reason, f.Message)
			}
			if got := log.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, "during=test") || !strings.Contains(got, tc.reason.String()) {
				t.Errorf("log: %q", got)
			}
			if tc.reason == Internal && !strings.Contains(log.String(), "disk full") {
				t.Errorf("the cause is missing: %q", log)
			}
		})
	}
	f := Wrap(SearchUnavailable, "search", cause, "Search is down.")
	if !errors.Is(f, SearchUnavailable) || errors.Is(f, NotFound) || !errors.Is(f, cause) {
		t.Error("errors.Is should see the reason and the cause, and nothing else")
	}
}
