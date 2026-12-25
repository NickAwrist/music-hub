// Package pairing issues one-time pairing codes and authenticates paired device keys.
package pairing

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/id"
)

const (
	CodeLife = 5 * time.Minute

	triesPerCode = 5
	// Global rate limit across codes so requesting new codes cannot bypass brute-force protection.
	triesOverall = 20
	triesWindow  = 10 * time.Minute

	maxNameLength = 100
)

// Device represents a paired phone.
type Device struct {
	ID       string
	Name     string
	PairedAt time.Time
}

// Store persists paired devices using SHA-256 hashes of their keys.
type Store interface {
	AddDevice(ctx context.Context, d Device, keyHash string) error
	Devices(ctx context.Context) ([]Device, error)
	// DeviceByKey returns fault.NotFound when no device matches keyHash.
	DeviceByKey(ctx context.Context, keyHash string) (Device, error)
	// RemoveDevice returns fault.NotFound when id does not exist.
	RemoveDevice(ctx context.Context, id string) error
}

// Invitation holds an active pairing code and connection metadata.
type Invitation struct {
	Code    string
	Address string
	Link    string
	Expires time.Time
}

type Service struct {
	store   Store
	address string
	now     func() time.Time

	mu      sync.Mutex
	code    string
	expires time.Time
	wrong   int
	misses  []time.Time
}

// New constructs a pairing Service targeting address. Pairing requires a non-empty address.
func New(store Store, address string) *Service {
	return &Service{store: store, address: address, now: time.Now}
}

// Start generates a new 6-digit code, invalidating any prior code. Returns fault.NotReady if address is empty.
func (s *Service) Start() (Invitation, error) {
	if s.address == "" {
		return Invitation{}, fault.New(fault.NotReady, "pairing.start",
			"Phones can't reach this hub yet, so there is no code. Put its address in ~/.config/musichub/hub.env, such as MUSICHUB_ADDRESS=https://hub.example.ts.net:8210, and restart hubd.")
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return Invitation{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.code, s.expires, s.wrong = fmt.Sprintf("%06d", n), s.now().Add(CodeLife), 0
	return Invitation{
		Code:    s.code,
		Address: s.address,
		Link:    "musichub://pair?url=" + url.QueryEscape(s.address) + "&code=" + s.code,
		Expires: s.expires,
	}, nil
}

// Pair exchanges an active pairing code for a device record and a one-time plaintext device key.
func (s *Service) Pair(ctx context.Context, code, name string) (Device, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for len(s.misses) > 0 && now.Sub(s.misses[0]) >= triesWindow {
		s.misses = s.misses[1:]
	}
	if len(s.misses) >= triesOverall {
		return Device{}, "", fault.New(fault.TooManyTries, "pairing.pair", "Too many wrong codes. Pairing is paused for a few minutes.")
	}
	if s.code != "" && !now.Before(s.expires) {
		s.code = ""
	}
	if s.code == "" || subtle.ConstantTimeCompare([]byte(code), []byte(s.code)) != 1 {
		s.misses = append(s.misses, now)
		if s.wrong++; s.wrong >= triesPerCode {
			s.code = ""
		}
		// Return the same error for wrong, used, and expired codes to avoid leaking code state.
		return Device{}, "", fault.New(fault.PairingCodeRejected, "pairing.pair", "That code is wrong or no longer works. Run `hub pair` for a new one.")
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return Device{}, "", err
	}
	key := base64.RawURLEncoding.EncodeToString(raw)
	d := Device{ID: id.New("phone"), Name: cleanName(name), PairedAt: now}
	if err := s.store.AddDevice(ctx, d, hash(key)); err != nil {
		return Device{}, "", err
	}
	s.code = ""
	return d, key, nil
}

func cleanName(name string) string {
	name = strings.Join(strings.Fields(strings.ToValidUTF8(name, "")), " ")
	if runes := []rune(name); len(runes) > maxNameLength {
		name = string(runes[:maxNameLength])
	}
	if name == "" {
		return "iPhone"
	}
	return name
}

// SHA-256 is sufficient because device keys carry 256 bits of random entropy.
func hash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// Authenticate resolves key to its paired Device or returns fault.Unauthenticated.
func (s *Service) Authenticate(ctx context.Context, key string) (Device, error) {
	d, err := s.store.DeviceByKey(ctx, hash(key))
	if errors.Is(err, fault.NotFound) {
		return Device{}, fault.Wrap(fault.Unauthenticated, "pairing.authenticate", err, "The hub doesn't know this phone. Pair it again.")
	}
	return d, err
}

func (s *Service) Devices(ctx context.Context) ([]Device, error) { return s.store.Devices(ctx) }

func (s *Service) Remove(ctx context.Context, id string) error { return s.store.RemoveDevice(ctx, id) }
