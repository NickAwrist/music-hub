package rpc

import (
	"net/http"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/gen/hub/v1/hubv1connect"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/pairing"
	"github.com/NickAwrist/music-hub/internal/store"
	"github.com/NickAwrist/music-hub/internal/wire"
)

func TestWhoMayCallWhat(t *testing.T) {
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p := pairing.New(db, "https://hub.example")
	invitation, err := p.Start()
	if err != nil {
		t.Fatal(err)
	}
	_, phoneKey, err := p.Pair(t.Context(), invitation.Code, "")
	if err != nil {
		t.Fatal(err)
	}
	g := guard{localKey: "the-local-key", pairing: p}
	admit := func(key, procedure string) connect.Code {
		h := http.Header{}
		if key != "" {
			h.Set("Authorization", "Bearer "+key)
		}
		_, err := g.admit(t.Context(), procedure, h)
		if err == nil {
			return 0
		}
		return wire.Error(fault.From("", err)).Code()
	}

	services := hubv1.File_hub_v1_hub_proto.Services()
	for i := range services.Len() {
		methods := services.Get(i).Methods()
		for j := range methods.Len() {
			procedure := "/" + string(services.Get(i).FullName()) + "/" + string(methods.Get(j).Name())
			if _, listed := allowed[procedure]; !listed {
				t.Errorf("%s is missing from the list", procedure)
			}
			open := procedure == hubv1connect.PairingServicePairProcedure
			for _, key := range []string{"", "a-wrong-key"} {
				if code := admit(key, procedure); (code == 0) != open || !open && code != connect.CodeUnauthenticated {
					t.Errorf("%s with key %q: %v", procedure, key, code)
				}
			}
		}
	}

	for i := range services.Len() {
		if name := services.Get(i).Name(); name != "PlaylistService" && name != "CatalogService" && name != "LibraryService" {
			continue
		}
		for j := range services.Get(i).Methods().Len() {
			procedure := "/" + string(services.Get(i).FullName()) + "/" + string(services.Get(i).Methods().Get(j).Name())
			if code := admit(phoneKey, procedure); code != 0 {
				t.Errorf("%s from a phone: %v", procedure, code)
			}
		}
	}

	for procedure, want := range map[string]struct{ local, phone connect.Code }{
		hubv1connect.DeviceServiceConnectProcedure:       {local: connect.CodePermissionDenied},
		hubv1connect.PlaybackServicePlaySongProcedure:    {},
		hubv1connect.PlaylistServiceGetPlaylistProcedure: {},
		hubv1connect.PlaylistServiceAddSongsProcedure:    {},
		hubv1connect.PairingServiceStartPairingProcedure: {phone: connect.CodePermissionDenied},
		hubv1connect.PairingServiceRemoveDeviceProcedure: {phone: connect.CodePermissionDenied},
		"/hub.v1.PlaybackService/SomethingNew":           {connect.CodePermissionDenied, connect.CodePermissionDenied},
	} {
		if got := admit("the-local-key", procedure); got != want.local {
			t.Errorf("%s from the command line: %v", procedure, got)
		}
		if got := admit(phoneKey, procedure); got != want.phone {
			t.Errorf("%s from a phone: %v", procedure, got)
		}
	}
}
