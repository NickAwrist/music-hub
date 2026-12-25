package rpc

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/emptypb"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/gen/hub/v1/hubv1connect"
	"github.com/NickAwrist/music-hub/internal/cover"
	"github.com/NickAwrist/music-hub/internal/device"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/library"
	"github.com/NickAwrist/music-hub/internal/pairing"
	"github.com/NickAwrist/music-hub/internal/playlist"
	"github.com/NickAwrist/music-hub/internal/store"
)

func capture(t *testing.T) *bytes.Buffer {
	var out bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	return &out
}

// info returns the ErrorInfo every error from the hub must carry.
func info(t *testing.T, err error) *hubv1.ErrorInfo {
	t.Helper()
	var failed *connect.Error
	if !errors.As(err, &failed) {
		t.Fatalf("not a Connect error: %v", err)
	}
	for _, d := range failed.Details() {
		if v, err := d.Value(); err == nil {
			if i, ok := v.(*hubv1.ErrorInfo); ok {
				return i
			}
		}
	}
	t.Fatalf("a bare error reached the wire: %v", err)
	return nil
}

// Exercise every RPC procedure through Handler without a key, then with keys while
// downstream dependencies panic or have a closed database.
func TestNoBareErrors(t *testing.T) {
	log := capture(t)
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	p := pairing.New(db, "https://hub.example")
	invitation, err := p.Start()
	if err != nil {
		t.Fatal(err)
	}
	_, phoneKey, err := p.Pair(t.Context(), invitation.Code, "")
	if err != nil {
		t.Fatal(err)
	}
	const localKey = "the-local-key"
	covers, err := cover.NewStore(t.TempDir(), db)
	if err != nil {
		t.Fatal(err)
	}
	// No finder and no player: those handlers panic. The rest find the database closed.
	server := httptest.NewServer(Handler(Services{
		Playlists: playlist.New(db, nil, db, nil, nil, covers), Library: library.New(db, nil, covers, nil), Covers: covers, Devices: device.NewHub(device.DefaultConfig()), Pairing: p, LocalKey: localKey,
	}))
	defer server.Close()

	call := func(procedure, key string, streams bool) error {
		c := connect.NewClient[emptypb.Empty, emptypb.Empty](http.DefaultClient, server.URL+procedure)
		r := connect.NewRequest(&emptypb.Empty{})
		if key != "" {
			r.Header().Set("Authorization", "Bearer "+key)
		}
		if !streams {
			_, err := c.CallUnary(t.Context(), r)
			return err
		}
		stream, err := c.CallServerStream(t.Context(), r)
		if err != nil {
			return err
		}
		defer stream.Close()
		for stream.Receive() {
		}
		return stream.Err()
	}
	each := func(do func(procedure string, streams bool)) {
		services := hubv1.File_hub_v1_hub_proto.Services()
		for i := range services.Len() {
			methods := services.Get(i).Methods()
			for j := range methods.Len() {
				do("/"+string(services.Get(i).FullName())+"/"+string(methods.Get(j).Name()), methods.Get(j).IsStreamingServer())
			}
		}
	}

	each(func(procedure string, streams bool) {
		want := hubv1.ErrorReason_ERROR_REASON_UNAUTHENTICATED
		if procedure == hubv1connect.PairingServicePairProcedure {
			want = hubv1.ErrorReason_ERROR_REASON_PAIRING_CODE_REJECTED
		}
		if got := info(t, call(procedure, "", streams)); got.Reason != want {
			t.Errorf("%s without a key: %v", procedure, got)
		}
	})
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	each(func(procedure string, streams bool) {
		for _, key := range []string{localKey, phoneKey} {
			log.Reset()
			err := call(procedure, key, streams)
			if err == nil {
				if procedure != hubv1connect.PairingServiceStartPairingProcedure {
					t.Errorf("%s should have failed", procedure)
				}
				continue
			}
			got := info(t, err)
			if got.Message == "" || got.Reason == 0 {
				t.Errorf("%s: %v", procedure, got)
			}
			if got.Reason == hubv1.ErrorReason_ERROR_REASON_INTERNAL && got.Message != "Something went wrong in the hub; its log says what." {
				t.Errorf("%s told a caller too much: %q", procedure, got.Message)
			}
			if n := strings.Count(log.String(), "msg=failed"); n != 1 || !strings.Contains(log.String(), procedure) {
				t.Errorf("%s was logged %d times", procedure, n)
			}
			if strings.Contains(log.String(), localKey) || strings.Contains(log.String(), phoneKey) || strings.Contains(log.String(), invitation.Code) {
				t.Errorf("%s logged a key or a code", procedure)
			}
		}
	})
}

func TestAnswer(t *testing.T) {
	over, cancel := context.WithCancel(t.Context())
	cancel()
	for name, tc := range map[string]struct {
		ctx  context.Context
		call func() error
		want fault.Reason
	}{
		"unknown":            {t.Context(), func() error { return errors.New("disk full") }, fault.Internal},
		"panic":              {t.Context(), func() error { panic("boom") }, fault.Internal},
		"cancelled":          {t.Context(), func() error { return context.Canceled }, fault.Canceled},
		"late":               {t.Context(), func() error { return context.DeadlineExceeded }, fault.Timeout},
		"broken by the end":  {over, func() error { return errors.New("interrupted") }, fault.Canceled},
		"a fault at the end": {over, func() error { return fault.New(fault.PhoneStreamEnded, "op", "Gone.") }, fault.PhoneStreamEnded},
		"one too big":        {t.Context(), func() error { return connect.NewError(connect.CodeResourceExhausted, errors.New("size")) }, fault.InvalidRequest},
		"an unreadable one":  {t.Context(), func() error { return connect.NewError(connect.CodeInvalidArgument, errors.New("unmarshal")) }, fault.InvalidRequest},
	} {
		t.Run(name, func(t *testing.T) {
			log := capture(t)
			got := info(t, answer(tc.ctx, "/a/procedure", tc.call))
			if fault.Reason(got.Reason) != tc.want || strings.Count(log.String(), "msg=failed") != 1 {
				t.Errorf("%v, log %q", got, log)
			}
			if name == "panic" && !strings.Contains(log.String(), "boom") {
				t.Errorf("the panic isn't in the log: %q", log)
			}
		})
	}
}
