package rpc

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/emptypb"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/gen/hub/v1/hubv1connect"
	"github.com/NickAwrist/music-hub/internal/client"
	"github.com/NickAwrist/music-hub/internal/cover"
	"github.com/NickAwrist/music-hub/internal/device"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/pairing"
)

func newDoor(t *testing.T) *httptest.Server {
	t.Helper()
	db, phones, s := newServices(t)
	covers, err := cover.NewStore(t.TempDir(), db)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(Handler(Services{
		Playback: s.playback, Playlists: s.playlists, Library: s.library, Covers: covers,
		Devices: phones, Pairing: pairing.New(db, "https://hub.example"), LocalKey: "the-local-key",
	}))
	t.Cleanup(server.Close)
	return server
}

// oneFailure verifies the request was logged once and did not leak the pairing code "123456".
func oneFailure(t *testing.T, log *bytes.Buffer) {
	t.Helper()
	if strings.Count(log.String(), "msg=failed") != 1 || strings.Contains(log.String(), "123456") {
		t.Errorf("log: %q", log)
	}
}

// Verify Connect-layer rejections before handlers run still emit ErrorInfo and log once.
func TestUnreadableRequests(t *testing.T) {
	server := newDoor(t)
	hub := client.New(server.URL, "the-local-key")
	big := bytes.Repeat([]byte{1}, maxRequestBytes)
	raw := func(path, kind, body string) func() error {
		return func() error {
			r, err := http.Post(server.URL+path, kind, strings.NewReader(body))
			if err != nil {
				return err
			}
			defer r.Body.Close()
			return readError(r)
		}
	}
	for name, tc := range map[string]struct {
		call func() error
		says string
	}{
		"too big": {func() error {
			_, err := hub.SetSongCover(t.Context(), connect.NewRequest(&hubv1.SetSongCoverRequest{Image: big}))
			return err
		}, "4 MB at most"},
		"garbled":        {raw(hubv1connect.PairingServicePairProcedure, "application/proto", "\xff\xff\xff"), "could not be read"},
		"garbled code":   {raw(hubv1connect.PairingServicePairProcedure, "application/json", `{"code": 123456}`), "could not be read"},
		"unknown format": {raw(hubv1connect.PairingServicePairProcedure, "text/plain", "code=123456"), "kind of request"},
		"cut short": {func() error {
			c, err := net.Dial("tcp", server.Listener.Addr().String())
			if err != nil {
				return err
			}
			defer c.Close()
			fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: hub\r\nContent-Type: application/proto\r\nContent-Length: 99\r\n\r\nabc", hubv1connect.PairingServicePairProcedure)
			if err := c.(*net.TCPConn).CloseWrite(); err != nil {
				return err
			}
			r, err := http.ReadResponse(bufio.NewReader(c), nil)
			if err != nil {
				return err
			}
			defer r.Body.Close()
			return readError(r)
		}, "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			log := capture(t)
			got := info(t, tc.call())
			if got.Reason != hubv1.ErrorReason_ERROR_REASON_INVALID_REQUEST || !strings.Contains(got.Message, tc.says) {
				t.Errorf("%v", got)
			}
			oneFailure(t, log)
		})
	}
}

// readError reads a plain HTTP answer the way a Connect client does.
func readError(r *http.Response) error {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", r.Header.Get("Content-Type"))
		w.WriteHeader(r.StatusCode)
		_, _ = io.Copy(w, r.Body)
	}))
	defer server.Close()
	_, err := connect.NewClient[emptypb.Empty, emptypb.Empty](http.DefaultClient, server.URL).CallUnary(context.Background(), connect.NewRequest(&emptypb.Empty{}))
	return err
}

func TestUnknownAddresses(t *testing.T) {
	server := newDoor(t)
	for path, want := range map[string]hubv1.ErrorReason{
		"/":            hubv1.ErrorReason_ERROR_REASON_NOT_FOUND,
		"/covers/":     hubv1.ErrorReason_ERROR_REASON_NOT_FOUND,
		"/favicon.ico": hubv1.ErrorReason_ERROR_REASON_NOT_FOUND,
		hubv1connect.PlaylistServiceListPlaylistsProcedure: hubv1.ErrorReason_ERROR_REASON_INVALID_REQUEST, // needs a POST
	} {
		t.Run(path, func(t *testing.T) {
			log := capture(t)
			r, err := http.Get(server.URL + path)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Body.Close()
			if got := info(t, readError(r)); got.Reason != want {
				t.Errorf("%v", got)
			}
			oneFailure(t, log)
		})
	}

	// Unknown Connect POST procedures must return CodeUnimplemented so newer apps can gate features.
	for _, path := range []string{"/hub.v1.LibraryService/Later", "/hub.v1.LaterService/Do"} {
		log := capture(t)
		_, err := connect.NewClient[emptypb.Empty, emptypb.Empty](http.DefaultClient, server.URL+path).CallUnary(t.Context(), connect.NewRequest(&emptypb.Empty{}))
		if connect.CodeOf(err) != connect.CodeUnimplemented {
			t.Errorf("%s: %v", path, err)
		}
		oneFailure(t, log)
	}
}

func TestCoverRange(t *testing.T) {
	db, _, _ := newServices(t)
	covers, err := cover.NewStore(t.TempDir(), db)
	if err != nil {
		t.Fatal(err)
	}
	var name string
	if err := covers.Keep(picture(t, 1), func(n string) error { name = n; return nil }); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(Handler(Services{Covers: covers, Devices: device.NewHub(device.DefaultConfig()), Pairing: pairing.New(db, "https://hub.example"), LocalKey: "the-local-key"}))
	defer server.Close()
	get := func(part string) *http.Response {
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+cover.Path+name, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer the-local-key")
		r.Header.Set("Range", part)
		w, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Body.Close() })
		return w
	}
	log := capture(t)
	if w := get("bytes=0-3"); w.StatusCode != http.StatusPartialContent || log.Len() > 0 {
		t.Errorf("a good range: %d, %q", w.StatusCode, log)
	}
	w := get("bytes=999999-")
	if w.Header.Get("Cache-Control") != "" {
		t.Error("the refusal may be cached")
	}
	if got := info(t, readError(w)); got.Reason != hubv1.ErrorReason_ERROR_REASON_INVALID_REQUEST {
		t.Errorf("%v", got)
	}
	oneFailure(t, log)
}

// A 5xx written after Answer succeeded maps to Internal rather than InvalidRequest.
func TestRefusedAfterTheHandler(t *testing.T) {
	log := capture(t)
	w := httptest.NewRecorder()
	handler := catchRefusals(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := answer(r.Context(), "/a/procedure", func() error { return nil }); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/a/procedure", nil))
	r := w.Result()
	var failed *connect.Error
	if err := readError(r); !errors.As(err, &failed) || fault.Reason(info(t, err).Reason) != fault.Internal {
		t.Errorf("%v", err)
	}
	oneFailure(t, log)
}
