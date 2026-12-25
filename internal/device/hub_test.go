package device

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/playback"
	"github.com/NickAwrist/music-hub/internal/song"
)

type ear struct {
	reports []playback.Report
	answers []playback.Answer
}

func (e *ear) Reported(r playback.Report) { e.reports = append(e.reports, r) }
func (e *ear) Answered(a playback.Answer) { e.answers = append(e.answers, a) }

type line struct {
	commands []*hubv1.DeviceCommand
	beats    atomic.Int32 // read while the stream still runs
	ended    error
	hangUp   context.CancelFunc
}

func dial(t *testing.T, h *Hub, info Info) *line {
	ctx, cancel := context.WithCancel(t.Context())
	l := &line{hangUp: cancel}
	go func() {
		l.ended = h.Serve(ctx, info, func(m *hubv1.ConnectResponse) error {
			if c := m.GetCommand(); c != nil {
				l.commands = append(l.commands, c)
			} else {
				l.beats.Add(1)
			}
			return nil
		})
	}()
	synctest.Wait()
	return l
}

func newHub() (*Hub, *ear) {
	h, e := NewHub(DefaultConfig()), &ear{}
	h.Listen(e, func() error { return nil })
	return h, e
}

func run(id string) playback.Run {
	return playback.Run{ID: id, Items: []playback.Item{{Source: song.Source{Provider: song.ProviderAppleMusic, ExternalID: "1"}}}}
}

func send(t *testing.T, h *Hub, id string) playback.Delivery {
	t.Helper()
	d, err := h.Play(t.Context(), run(id))
	if err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
	return d
}

func TestKeptPlayIsSentWithinAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := newHub()
		if send(t, h, "old") != playback.Asleep || send(t, h, "new") != playback.Asleep {
			t.Fatal("nobody is there to get it")
		}
		time.Sleep(59 * time.Second)
		l := dial(t, h, Info{DeviceID: "a"})
		if len(l.commands) != 1 || l.commands[0].Id != "new" {
			t.Fatalf("got %v", l.commands)
		}
		if left := time.Until(l.commands[0].ExpiresAt.AsTime()); left != 15*time.Second {
			t.Errorf("expires in %v", left)
		}
		l.hangUp()
		synctest.Wait()

		send(t, h, "stale")
		time.Sleep(61 * time.Second)
		l = dial(t, h, Info{DeviceID: "a"})
		if len(l.commands) != 0 {
			t.Errorf("got a request from over a minute ago: %v", l.commands)
		}
		l.hangUp()
	})
}

func TestStopDropsAKeptPlay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := newHub()
		send(t, h, "x")
		_, _ = h.Control(t.Context(), "c", playback.ActionStop)
		l := dial(t, h, Info{DeviceID: "a"})
		if len(l.commands) != 0 {
			t.Errorf("got %v", l.commands)
		}
		l.hangUp()
	})
}

func TestPlayLostWithTheStreamIsSentAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := newHub()
		l := dial(t, h, Info{DeviceID: "a"})
		send(t, h, "x")
		l.hangUp()
		synctest.Wait()
		other := dial(t, h, Info{DeviceID: "b"})
		if len(other.commands) != 0 {
			t.Error("another phone got it as well")
		}
		other.hangUp()
		synctest.Wait()
		l = dial(t, h, Info{DeviceID: "a"})
		if len(l.commands) != 1 || l.commands[0].Id != "x" {
			t.Fatalf("got %v", l.commands)
		}
		if err := h.ReportResult("a", &hubv1.ReportResultRequest{CommandId: "x", Status: hubv1.CommandStatus_COMMAND_STATUS_DONE}); err != nil {
			t.Fatal(err)
		}
		l.hangUp()
		synctest.Wait()
		if l = dial(t, h, Info{DeviceID: "a"}); len(l.commands) != 0 {
			t.Error("sent again after it was acknowledged")
		}
		l.hangUp()
	})
}

func TestSilentPhoneIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := newHub()
		l := dial(t, h, Info{DeviceID: "a"})
		for range 4 { // answers heartbeats
			time.Sleep(15 * time.Second)
			if err := h.ReportPlayback("a", &hubv1.ReportPlaybackRequest{}); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		if !h.Status().Connected || l.beats.Load() != 5 {
			t.Fatalf("connected %v after %d heartbeats", h.Status().Connected, l.beats.Load())
		}
		time.Sleep(35 * time.Second)
		if h.Status().Connected {
			t.Error("still counts as connected")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if !errors.Is(l.ended, fault.PhoneStreamEnded) {
			t.Errorf("stream ended with %v", l.ended)
		}
	})
}

func TestRealPhoneWinsOverStandIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, e := newHub()
		phone := dial(t, h, Info{DeviceID: "real"})
		standIn := dial(t, h, Info{DeviceID: "fake", Simulated: true}) // connects later
		send(t, h, "x")
		if len(phone.commands) != 1 || len(standIn.commands) != 0 {
			t.Error("the stand-in got the command")
		}
		if err := h.ReportPlayback("fake", &hubv1.ReportPlaybackRequest{}); err != nil {
			t.Fatal(err)
		}
		if len(e.reports) != 0 {
			t.Error("the stand-in's report counted")
		}
		phone.hangUp()
		synctest.Wait()
		_ = h.ReportPlayback("fake", &hubv1.ReportPlaybackRequest{})
		if len(e.reports) != 1 || !e.reports[0].Simulated || !h.Status().Simulated {
			t.Errorf("reports %+v", e.reports)
		}
		standIn.hangUp()
	})
}

func TestResultsCountOnceAndOnlyFromTheRightPhone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, e := newHub()
		b := dial(t, h, Info{DeviceID: "b"})
		time.Sleep(time.Second)
		a := dial(t, h, Info{DeviceID: "a"})
		send(t, h, "x")
		done := &hubv1.ReportResultRequest{CommandId: "x", Status: hubv1.CommandStatus_COMMAND_STATUS_DONE}
		waiting := &hubv1.ReportResultRequest{CommandId: "x", Status: hubv1.CommandStatus_COMMAND_STATUS_WAITING_FOR_AUDIO}
		_ = h.ReportResult("b", done)
		_ = h.ReportResult("a", waiting)
		_ = h.ReportResult("a", done)
		_ = h.ReportResult("a", done)
		if len(e.answers) != 2 || e.answers[1].Kind != playback.AnswerDone {
			t.Errorf("answers %+v", e.answers)
		}
		if err := h.ReportResult("stranger", done); !errors.Is(err, fault.NotReady) {
			t.Errorf("err = %v", err)
		}
		a.hangUp()
		b.hangUp()
	})
}

func TestRemovedPhoneIsCutOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := newHub()
		l := dial(t, h, Info{DeviceID: "a"})
		h.Remove("a")
		synctest.Wait()
		if !errors.Is(l.ended, fault.Unauthenticated) || h.Status().Connected {
			t.Errorf("ended %v, connected %v", l.ended, h.Status().Connected)
		}
	})
}

func TestLibraryAnswerTimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := newHub()
		if _, err := NewLibrary(h).Playlists(t.Context()); !errors.Is(err, fault.PhoneAsleep) {
			t.Errorf("no phone: %v", err)
		}
		l := dial(t, h, Info{DeviceID: "a"})
		if _, err := NewLibrary(h).Playlists(t.Context()); !errors.Is(err, fault.PhoneNoAnswer) {
			t.Errorf("mute phone: %v", err)
		}
		l.hangUp()
	})
}

func TestAskingWhatBecameOfAnAddStartsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := newHub()
		l := dial(t, h, Info{DeviceID: "a"})
		stop := make(chan struct{})
		go func() { // answers heartbeats
			for {
				select {
				case <-stop:
					return
				case <-time.After(10 * time.Second):
					_ = h.ReportPlayback("a", &hubv1.ReportPlaybackRequest{})
				}
			}
		}()
		library := NewLibrary(h)
		if _, err := library.Add(t.Context(), "cmd-1", "lib", []string{"1"}); !errors.Is(err, fault.PhoneNoAnswer) {
			t.Fatalf("err = %v", err)
		}
		if _, err := library.Outcome(t.Context(), "cmd-1"); !errors.Is(err, fault.PhoneNoAnswer) {
			t.Fatalf("err = %v", err)
		}
		synctest.Wait()
		again := l.commands[1]
		if again.Id != "cmd-1" || again.Action != nil || time.Until(again.ExpiresAt.AsTime()) > 0 {
			t.Errorf("sent %v", again)
		}
		go func() {
			time.Sleep(time.Second)
			_ = h.ReportResult("a", &hubv1.ReportResultRequest{CommandId: "cmd-1", Status: hubv1.CommandStatus_COMMAND_STATUS_DONE,
				Payload: &hubv1.ReportResultRequest_PlaylistContents{PlaylistContents: &hubv1.LibraryPlaylistContents{Complete: true}}})
		}()
		if got, err := library.Outcome(t.Context(), "cmd-1"); err != nil || !got.Complete {
			t.Errorf("%+v, %v", got, err)
		}
		close(stop)
		l.hangUp()
	})
}

func TestSilentStreamCannotComeBackToLife(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := newHub()
		l := dial(t, h, Info{DeviceID: "a"})
		time.Sleep(time.Second)
		_ = h.ReportPlayback("a", &hubv1.ReportPlaybackRequest{})
		time.Sleep(35*time.Second + 100*time.Millisecond) // past silence threshold before the next periodic check
		if send(t, h, "x") != playback.Asleep {
			t.Fatal("sent to a silent phone")
		}
		_ = h.ReportPlayback("a", &hubv1.ReportPlaybackRequest{})
		synctest.Wait()
		if !errors.Is(l.ended, fault.PhoneStreamEnded) {
			t.Fatalf("the stream lives on: %v", l.ended)
		}
		if l = dial(t, h, Info{DeviceID: "a"}); len(l.commands) != 1 || l.commands[0].Id != "x" {
			t.Errorf("the kept play is stranded: %v", l.commands)
		}
		l.hangUp()

		l = dial(t, h, Info{DeviceID: "b"})
		time.Sleep(time.Second)
		_ = h.ReportPlayback("b", &hubv1.ReportPlaybackRequest{})
		time.Sleep(35*time.Second + 100*time.Millisecond)
		_ = h.ReportPlayback("b", &hubv1.ReportPlaybackRequest{}) // before any periodic check ran
		synctest.Wait()
		if !errors.Is(l.ended, fault.PhoneStreamEnded) {
			t.Errorf("a late report revived it: %v", l.ended)
		}
	})
}

func TestStatusSaysSinceWhenAndWhyThePhoneIsAsleep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, _ := newHub()
		check := func(since time.Time, why string) {
			t.Helper()
			if s := h.Status(); s.Connected || !s.AsleepSince.Equal(since) || s.AsleepReason != why {
				t.Errorf("%+v, want since %v: %s", s, since, why)
			}
		}
		started := time.Now()
		time.Sleep(time.Minute)
		check(started, "No phone has connected since the hub started.")

		l := dial(t, h, Info{DeviceID: "a"})
		if s := h.Status(); s != (playback.PhoneStatus{Connected: true}) {
			t.Errorf("connected, yet %+v", s)
		}
		time.Sleep(time.Second)
		l.hangUp()
		synctest.Wait()
		left := time.Now()
		time.Sleep(time.Minute)
		check(left, "The phone closed the connection.")

		dial(t, h, Info{DeviceID: "a"})
		silent := time.Now().Add(DefaultConfig().Silence)
		time.Sleep(time.Minute)
		check(silent, errSilent.Message)
	})
}
