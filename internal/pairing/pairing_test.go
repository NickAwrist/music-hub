package pairing_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/pairing"
	"github.com/NickAwrist/music-hub/internal/store"
)

const address = "https://hub.example:8210"

func open(t *testing.T) *store.Store {
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func start(t *testing.T, s *pairing.Service) string {
	t.Helper()
	invitation, err := s.Start()
	if err != nil {
		t.Fatal(err)
	}
	return invitation.Code
}

// wrong is a code that isn't the live one.
func wrong(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

func TestPairOnceAndUseTheKey(t *testing.T) {
	db := open(t)
	s := pairing.New(db, address)
	invitation, err := s.Start()
	if err != nil {
		t.Fatal(err)
	}
	if len(invitation.Code) != 6 || invitation.Link != "musichub://pair?url=https%3A%2F%2Fhub.example%3A8210&code="+invitation.Code {
		t.Errorf("invitation %+v", invitation)
	}
	d, key, err := s.Pair(t.Context(), invitation.Code, " My\nphone ")
	if err != nil || d.Name != "My phone" || len(key) < 40 {
		t.Fatalf("%+v, %d characters of key, %v", d, len(key), err)
	}
	if got, err := s.Authenticate(t.Context(), key); err != nil || got.ID != d.ID {
		t.Errorf("the key belongs to %+v, %v", got, err)
	}
	if _, _, err := s.Pair(t.Context(), invitation.Code, "again"); !errors.Is(err, fault.PairingCodeRejected) {
		t.Errorf("used code: %v", err)
	}
	if err := s.Remove(t.Context(), d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(t.Context(), key); !errors.Is(err, fault.Unauthenticated) {
		t.Errorf("removed phone's key: %v", err)
	}
	if err := s.Remove(t.Context(), d.ID); !errors.Is(err, fault.NotFound) {
		t.Errorf("removed twice: %v", err)
	}
}

func TestNoCodeWithoutAnAddress(t *testing.T) {
	if invitation, err := pairing.New(open(t), "").Start(); !errors.Is(err, fault.NotReady) || invitation.Code != "" {
		t.Errorf("%+v, %v", invitation, err)
	}
}

func TestStoreNeverSeesTheKey(t *testing.T) {
	spy := &spyStore{Store: open(t)}
	s := pairing.New(spy, address)
	_, key, err := s.Pair(t.Context(), start(t, s), "")
	if err != nil {
		t.Fatal(err)
	}
	if spy.hash == "" || strings.Contains(spy.hash, key) {
		t.Error("the key itself was stored")
	}
}

type spyStore struct {
	pairing.Store
	hash string
}

func (s *spyStore) AddDevice(ctx context.Context, d pairing.Device, hash string) error {
	s.hash = hash
	return s.Store.AddDevice(ctx, d, hash)
}

func TestCodesThatDoNotWork(t *testing.T) {
	db := open(t)
	synctest.Test(t, func(t *testing.T) {
		s := pairing.New(db, address)
		try := func(code string) error { _, _, err := s.Pair(t.Context(), code, ""); return err }

		if err := try(""); !errors.Is(err, fault.PairingCodeRejected) {
			t.Errorf("no code is live: %v", err)
		}
		expired := start(t, s)
		time.Sleep(pairing.CodeLife)
		if err := try(expired); !errors.Is(err, fault.PairingCodeRejected) {
			t.Errorf("expired: %v", err)
		}
		replaced := start(t, s)
		live := start(t, s)
		if live != replaced {
			if err := try(replaced); !errors.Is(err, fault.PairingCodeRejected) {
				t.Errorf("replaced: %v", err)
			}
		}
		if err := try(live); err != nil {
			t.Errorf("four tries are left: %v", err)
		}
		time.Sleep(time.Hour)

		guessed := start(t, s)
		for range 5 {
			if err := try(wrong(guessed)); !errors.Is(err, fault.PairingCodeRejected) {
				t.Fatal(err)
			}
		}
		if err := try(guessed); !errors.Is(err, fault.PairingCodeRejected) {
			t.Errorf("the code should be dead after five wrong tries: %v", err)
		}
	})
}

func TestNewCodesDoNotBuyMoreGuesses(t *testing.T) {
	db := open(t)
	synctest.Test(t, func(t *testing.T) {
		s := pairing.New(db, address)
		for range 20 {
			if _, _, err := s.Pair(t.Context(), wrong(start(t, s)), ""); !errors.Is(err, fault.PairingCodeRejected) {
				t.Fatal(err)
			}
		}
		if _, _, err := s.Pair(t.Context(), start(t, s), ""); !errors.Is(err, fault.TooManyTries) {
			t.Errorf("a right code during the pause: %v", err)
		}
		time.Sleep(10 * time.Minute)
		if _, _, err := s.Pair(t.Context(), start(t, s), ""); err != nil {
			t.Errorf("after the pause: %v", err)
		}
	})
}
