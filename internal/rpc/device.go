package rpc

import (
	"context"
	"errors"
	"net/http"
	"time"

	"connectrpc.com/connect"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/device"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/pairing"
	"github.com/NickAwrist/music-hub/internal/song"
	"github.com/NickAwrist/music-hub/internal/wire"
)

// writeLimit caps how long writing a single stream message may block.
const writeLimit = 10 * time.Second

type writerKey struct{}

func withWriter(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), writerKey{}, http.NewResponseController(w))))
	})
}

type deviceServer struct{ devices *device.Hub }

// caller verifies that any claimed device ID matches the authenticated key's device ID.
func (deviceServer) caller(ctx context.Context, claimed string) (string, error) {
	id := deviceID(ctx)
	if claimed != "" && claimed != id {
		return "", fault.New(fault.Forbidden, "rpc.device", "This key belongs to another device id.")
	}
	return id, nil
}

func (s deviceServer) Connect(ctx context.Context, r *connect.Request[hubv1.ConnectRequest], stream *connect.ServerStream[hubv1.ConnectResponse]) error {
	id, err := s.caller(ctx, r.Msg.DeviceId)
	if err != nil {
		return err
	}
	info := device.Info{DeviceID: id, Name: r.Msg.DeviceName, Simulated: r.Msg.Simulated}
	for _, p := range r.Msg.Rails {
		info.Rails = append(info.Rails, song.Provider(p))
	}
	// Apply a write deadline per message so a stalled client cannot pin the stream indefinitely.
	limit, _ := ctx.Value(writerKey{}).(*http.ResponseController)
	bound := func() error { return limit.SetWriteDeadline(time.Now().Add(writeLimit)) }
	err = s.devices.Serve(ctx, info, func(m *hubv1.ConnectResponse) error {
		if err := bound(); err != nil {
			return err
		}
		return stream.Send(m)
	})
	return errors.Join(err, bound()) // Bound writing the final stream trailer.
}

func (s deviceServer) ReportPlayback(ctx context.Context, r *connect.Request[hubv1.ReportPlaybackRequest]) (*connect.Response[hubv1.ReportPlaybackResponse], error) {
	id, err := s.caller(ctx, r.Msg.DeviceId)
	if err == nil {
		err = s.devices.ReportPlayback(id, r.Msg)
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.ReportPlaybackResponse{}), nil
}

func (s deviceServer) ReportResult(ctx context.Context, r *connect.Request[hubv1.ReportResultRequest]) (*connect.Response[hubv1.ReportResultResponse], error) {
	if r.Msg.Status == hubv1.CommandStatus_COMMAND_STATUS_UNSPECIFIED {
		return nil, fault.New(fault.InvalidRequest, "rpc.device", "A result needs a status.")
	}
	id, err := s.caller(ctx, r.Msg.DeviceId)
	if err == nil {
		err = s.devices.ReportResult(id, r.Msg)
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.ReportResultResponse{}), nil
}

type pairingServer struct {
	pairing *pairing.Service
	devices *device.Hub
}

func (s pairingServer) StartPairing(context.Context, *connect.Request[hubv1.StartPairingRequest]) (*connect.Response[hubv1.StartPairingResponse], error) {
	invitation, err := s.pairing.Start()
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.StartPairingResponse{
		Code:      invitation.Code,
		Address:   invitation.Address,
		Link:      invitation.Link,
		ExpiresAt: wire.Time(invitation.Expires),
	}), nil
}

func (s pairingServer) Pair(ctx context.Context, r *connect.Request[hubv1.PairRequest]) (*connect.Response[hubv1.PairResponse], error) {
	d, key, err := s.pairing.Pair(ctx, r.Msg.Code, r.Msg.DeviceName)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&hubv1.PairResponse{DeviceId: d.ID, DeviceKey: key}), nil
}

func (s pairingServer) ListDevices(ctx context.Context, _ *connect.Request[hubv1.ListDevicesRequest]) (*connect.Response[hubv1.ListDevicesResponse], error) {
	all, err := s.pairing.Devices(ctx)
	if err != nil {
		return nil, err
	}
	out := &hubv1.ListDevicesResponse{}
	for _, d := range all {
		out.Devices = append(out.Devices, &hubv1.PairedDevice{Id: d.ID, Name: d.Name, PairedAt: wire.Time(d.PairedAt)})
	}
	return connect.NewResponse(out), nil
}

func (s pairingServer) RemoveDevice(ctx context.Context, r *connect.Request[hubv1.RemoveDeviceRequest]) (*connect.Response[hubv1.RemoveDeviceResponse], error) {
	if err := s.pairing.Remove(ctx, r.Msg.Id); err != nil {
		return nil, err
	}
	s.devices.Remove(r.Msg.Id)
	return connect.NewResponse(&hubv1.RemoveDeviceResponse{}), nil
}
