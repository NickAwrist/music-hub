package config

import (
	"errors"
	"testing"

	"github.com/NickAwrist/music-hub/internal/fault"
)

func TestAddress(t *testing.T) {
	for value, want := range map[string]string{
		"":                                 "",
		"https://hub.example.ts.net:8210":  "https://hub.example.ts.net:8210",
		"https://hub.example.ts.net:8210/": "https://hub.example.ts.net:8210",
		"http://127.0.0.1:8210":            "http://127.0.0.1:8210",
	} {
		t.Setenv("MUSICHUB_ADDRESS", value)
		if got, err := Address(); err != nil || got != want {
			t.Errorf("%q: %q, %v", value, got, err)
		}
	}
	for _, value := range []string{"hub.example.ts.net", "hub.example.ts.net:8210", "https://", "https://:8210", "ftp://hub.example", "https://hub.example/pair", "https://a@hub.example"} {
		t.Setenv("MUSICHUB_ADDRESS", value)
		if got, err := Address(); !errors.Is(err, fault.InvalidRequest) {
			t.Errorf("%q: %q, %v", value, got, err)
		}
	}
}
