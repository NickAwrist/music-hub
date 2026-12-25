package connector

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/NickAwrist/music-hub/internal/config"
	"github.com/NickAwrist/music-hub/internal/fault"
)

const (
	// Signed Cloudflare Access JWT header. Do not trust the unsigned email header.
	tokenHeader = "Cf-Access-Jwt-Assertion"
	// Allowed clock skew between Cloudflare and the local host.
	leeway = 30 * time.Second
	// Minimum interval between JWKS fetches.
	keysPause = 10 * time.Second
)

type access struct {
	tokens *oidc.IDTokenVerifier
	email  string
	now    func() time.Time
}

func newAccess(c config.Connector, keysURL string, now func() time.Time) *access {
	client := &http.Client{Transport: &paused{now: now}, Timeout: 10 * time.Second}
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), client), keysURL)
	return &access{
		tokens: oidc.NewVerifier("https://"+c.TeamDomain, keys, &oidc.Config{
			ClientID:             c.Audience,
			SupportedSigningAlgs: []string{oidc.RS256},
			SkipExpiryCheck:      true, // Checked in admit with explicit leeway.
		}),
		email: c.Email,
		now:   now,
	}
}

// admit verifies the Access JWT and email claim. Detailed causes are logged only.
func (a *access) admit(r *http.Request) error {
	raw := r.Header.Values(tokenHeader)
	if len(raw) != 1 {
		return unauthenticated(fault.New(fault.Unauthenticated, "connector.token", "The request has %d Access tokens.", len(raw)))
	}
	token, err := a.tokens.Verify(r.Context(), raw[0])
	if err != nil {
		return unauthenticated(err)
	}
	var claims struct {
		NotBefore float64 `json:"nbf"`
		Email     string  `json:"email"`
	}
	if err := token.Claims(&claims); err != nil {
		return unauthenticated(err)
	}
	now := a.now()
	switch {
	case !now.Before(token.Expiry.Add(leeway)):
		return unauthenticated(fault.New(fault.Unauthenticated, "connector.token", "The Access token has expired."))
	case claims.NotBefore > float64(now.Add(leeway).Unix()):
		return unauthenticated(fault.New(fault.Unauthenticated, "connector.token", "The Access token isn't valid yet."))
	case !strings.EqualFold(claims.Email, a.email):
		return forbidden(fault.New(fault.Forbidden, "connector.token", "The Access token is for someone else."))
	}
	return nil
}

func unauthenticated(why error) error {
	return fault.Wrap(fault.Unauthenticated, "connector.access", why, "Not signed in.")
}

func forbidden(why error) error {
	return fault.Wrap(fault.Forbidden, "connector.access", why, "Not allowed.")
}

// paused rate-limits JWKS fetches so forged tokens cannot trigger repeated upstream requests.
type paused struct {
	now  func() time.Time
	mu   sync.Mutex
	next time.Time
}

func (p *paused) RoundTrip(r *http.Request) (*http.Response, error) {
	p.mu.Lock()
	now := p.now()
	early := now.Before(p.next)
	if !early {
		p.next = now.Add(keysPause)
	}
	p.mu.Unlock()
	if early {
		return nil, fault.New(fault.NotReady, "connector.keys", "Cloudflare's keys were asked for a moment ago.")
	}
	return http.DefaultTransport.RoundTrip(r)
}
