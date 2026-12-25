package config

import (
	"cmp"
	"net/mail"
	"os"
	"regexp"
	"strings"

	"github.com/NickAwrist/music-hub/internal/fault"
)

// DefaultConnectorListen binds to loopback because Claude connects through Cloudflare Tunnel.
const DefaultConnectorListen = "127.0.0.1:8211"

// Connector holds settings for the optional Claude MCP connector.
type Connector struct {
	Listen     string
	Host       string
	TeamDomain string
	Audience   string
	Email      string
}

var (
	hostname   = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]([a-z0-9-]*[a-z0-9])?$`)
	teamDomain = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?\.cloudflareaccess\.com$`)
	audience   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// LoadConnector loads connector settings from environment variables.
// It returns (nil, nil) when none of the required variables are set.
func LoadConnector() (*Connector, error) {
	c := &Connector{Listen: cmp.Or(os.Getenv("MUSICHUB_CONNECTOR_LISTEN"), DefaultConnectorListen)}
	var missing, wrong []string
	settings := []struct {
		name  string
		into  *string
		valid func(string) bool
	}{
		{"MUSICHUB_CONNECTOR_HOST", &c.Host, hostname.MatchString},
		{"MUSICHUB_CONNECTOR_TEAM_DOMAIN", &c.TeamDomain, teamDomain.MatchString},
		{"MUSICHUB_CONNECTOR_AUDIENCE", &c.Audience, audience.MatchString},
		{"MUSICHUB_CONNECTOR_EMAIL", &c.Email, func(s string) bool {
			a, err := mail.ParseAddress(s)
			return err == nil && a.Address == s
		}},
	}
	for _, s := range settings {
		*s.into = os.Getenv(s.name)
		switch {
		case *s.into == "":
			missing = append(missing, s.name)
		case !s.valid(*s.into):
			wrong = append(wrong, s.name)
		}
	}
	switch {
	case len(missing) == len(settings):
		return nil, nil
	case len(missing) > 0:
		return nil, fault.New(fault.NotReady, "config.connector", "The connector stays off. It also needs %s.", strings.Join(missing, ", "))
	case len(wrong) > 0:
		return nil, fault.New(fault.NotReady, "config.connector", "The connector stays off. These don't look right: %s. See deploy/connector.env.example.", strings.Join(wrong, ", "))
	}
	return c, nil
}
