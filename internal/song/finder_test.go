package song

import (
	"context"
	"errors"
	"testing"

	"github.com/NickAwrist/music-hub/internal/fault"
)

type anything struct{}

func (anything) Resolve(context.Context, Request) (Resolution, error) { return Resolution{}, nil }

func TestOneBatchAtATime(t *testing.T) {
	requests := make([]Request, MaxRequests+1)
	for i := range requests {
		requests[i].ID = "a"
	}
	if answers, err := ResolveAll(t.Context(), anything{}, requests[:MaxRequests]); err != nil || len(answers) != MaxRequests {
		t.Errorf("%d answers, %v", len(answers), err)
	}
	if _, err := ResolveAll(t.Context(), anything{}, requests); !errors.Is(err, fault.InvalidRequest) {
		t.Errorf("one more: %v", err)
	}
}
