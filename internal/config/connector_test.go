package config

import (
	"errors"
	"strings"
	"testing"

	"github.com/NickAwrist/music-hub/internal/fault"
)

func TestLoadConnector(t *testing.T) {
	good := map[string]string{
		"MUSICHUB_CONNECTOR_HOST": "hub.example.dev", "MUSICHUB_CONNECTOR_TEAM_DOMAIN": "a-team.cloudflareaccess.com",
		"MUSICHUB_CONNECTOR_AUDIENCE": strings.Repeat("0a", 32), "MUSICHUB_CONNECTOR_EMAIL": "a@example.com",
	}
	load := func(t *testing.T, name, value string) (*Connector, error) {
		t.Setenv("MUSICHUB_CONNECTOR_LISTEN", "")
		for n, v := range good {
			t.Setenv(n, v)
		}
		if name != "" {
			t.Setenv(name, value)
		}
		return LoadConnector()
	}
	if c, err := load(t, "", ""); err != nil || c == nil || c.Listen != DefaultConnectorListen || c.Email != "a@example.com" {
		t.Errorf("%+v, %v", c, err)
	}
	for name, values := range map[string][]string{
		"MUSICHUB_CONNECTOR_HOST":        {"", "https://hub.example.dev", "hub.example.dev:443", "localhost", "*.example.dev"},
		"MUSICHUB_CONNECTOR_TEAM_DOMAIN": {"", "a-team", "https://a-team.cloudflareaccess.com", "a.b.cloudflareaccess.com", "a-team.cloudflareaccess.com.evil.dev"},
		"MUSICHUB_CONNECTOR_AUDIENCE":    {"", "short"},
		"MUSICHUB_CONNECTOR_EMAIL":       {"", "a", "A <a@example.com>"},
	} {
		for _, value := range values {
			c, err := load(t, name, value)
			if c != nil || !errors.Is(err, fault.NotReady) || !strings.Contains(err.Error(), name) {
				t.Errorf("%s=%q: %+v, %v", name, value, c, err)
			}
		}
	}
	for name := range good {
		t.Setenv(name, "")
	}
	if c, err := LoadConnector(); c != nil || err != nil {
		t.Errorf("without settings: %+v, %v", c, err)
	}
}
