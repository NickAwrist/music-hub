package main

import (
	"context"
	"flag"
	"time"

	"connectrpc.com/connect"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/qr"
)

func pair(ctx context.Context, a *app, args []string) error {
	flags := flag.NewFlagSet("pair", flag.ContinueOnError)
	noWait := flags.Bool("no-wait", false, "")
	if _, err := a.parse(flags, args); err != nil {
		return err
	}
	before, err := a.hub.ListDevices(ctx, connect.NewRequest(&hubv1.ListDevicesRequest{}))
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, d := range before.Msg.Devices {
		known[d.Id] = true
	}
	answer, err := a.hub.StartPairing(ctx, connect.NewRequest(&hubv1.StartPairingRequest{}))
	if err != nil {
		return err
	}
	invitation := answer.Msg
	expires := invitation.ExpiresAt.AsTime()
	code, err := qr.Encode(invitation.Link)
	if err != nil {
		return err
	}
	if err := a.show(invitation, func() {
		a.line("%s", code)
		a.line("Scan this with the app, or type in:")
		a.line("  Address  %s", invitation.Address)
		a.line("  Code     %s", invitation.Code)
		a.line("The code works once, until %s.", expires.Local().Format("15:04:05"))
	}); err != nil || *noWait {
		return err
	}

	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for time.Now().Before(expires.Add(2 * time.Second)) {
		select {
		case <-ctx.Done():
			return fault.Wrap(fault.Canceled, "hub", ctx.Err(), "Stopped waiting. The code remains valid until it expires.")
		case <-tick.C:
		}
		after, err := a.hub.ListDevices(ctx, connect.NewRequest(&hubv1.ListDevicesRequest{}))
		if err != nil {
			return err
		}
		for _, d := range after.Msg.Devices {
			if !known[d.Id] {
				return a.show(d, func() { a.line("Paired with %s (%s).", d.Name, d.Id) })
			}
		}
	}
	return fault.New(fault.PairingCodeRejected, "hub", "The pairing code expired before any phone paired. Run `hub pair` for a new one.")
}

func devices(ctx context.Context, a *app, args []string) error {
	words, err := a.parse(flag.NewFlagSet("devices", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	switch {
	case len(words) == 0:
		answer, err := a.hub.ListDevices(ctx, connect.NewRequest(&hubv1.ListDevicesRequest{}))
		if err != nil {
			return err
		}
		return a.show(answer.Msg, func() {
			if len(answer.Msg.Devices) == 0 {
				a.line("No phone is paired. Run: hub pair")
			}
			for _, d := range answer.Msg.Devices {
				a.line("%s  %s, paired %s", d.Id, d.Name, d.PairedAt.AsTime().Local().Format("2006-01-02 15:04"))
			}
		})
	case len(words) == 2 && words[0] == "remove":
		answer, err := a.hub.RemoveDevice(ctx, connect.NewRequest(&hubv1.RemoveDeviceRequest{Id: words[1]}))
		if err != nil {
			return err
		}
		return a.show(answer.Msg, func() { a.line("Removed device and revoked its key.") })
	}
	return misuse("Usage: hub devices [remove DEVICE-ID]")
}
