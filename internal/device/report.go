package device

import (
	"cmp"
	"time"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/playback"
	"github.com/NickAwrist/music-hub/internal/song"
)

// hear records activity from deviceID and closes the stream if it has already timed out. Caller holds mu.
func (h *Hub) hear(deviceID string) error {
	if _, known := h.simulated[deviceID]; !known {
		return fault.New(fault.NotReady, "device.report", "Connect before reporting.")
	}
	switch c := h.conns[deviceID]; {
	case c == nil:
	case h.silent(c):
		h.end(c, errSilent)
	default:
		c.heard = time.Now()
	}
	return nil
}

// acknowledge clears the retained pending play once a phone handles it. Caller holds mu.
func (h *Hub) acknowledge(commandID string) {
	if h.latest != nil && h.latest.command.Id == commandID {
		h.latest = nil
	}
}

// ReportPlayback records a player state report from deviceID and forwards it if active.
func (h *Hub) ReportPlayback(deviceID string, r *hubv1.ReportPlaybackRequest) error {
	h.mu.Lock()
	if err := h.hear(deviceID); err != nil {
		h.mu.Unlock()
		return err
	}
	h.acknowledge(r.CommandId)
	active := h.active()
	simulated := h.simulated[deviceID]
	h.mu.Unlock()
	if active != nil && active.DeviceID != deviceID {
		return nil // Ignore reports from non-active devices.
	}
	at := time.Now()
	if r.ObservedAt != nil {
		at = r.ObservedAt.AsTime()
	}
	h.listener.Reported(playback.Report{
		DeviceID:   deviceID,
		Simulated:  simulated,
		CommandID:  r.CommandId,
		State:      playback.State(r.State),
		ItemIndex:  int(r.ItemIndex),
		Provider:   song.Provider(r.Provider),
		ExternalID: r.ExternalId,
		Title:      r.Title,
		Artist:     r.Artist,
		Position:   time.Duration(r.PositionMs) * time.Millisecond,
		At:         at,
		Message:    r.Message,
	})
	return nil
}

// ReportResult processes a command result from deviceID, ignoring duplicates, unknown IDs, and mismatched devices.
func (h *Hub) ReportResult(deviceID string, r *hubv1.ReportResultRequest) error {
	h.mu.Lock()
	if err := h.hear(deviceID); err != nil {
		h.mu.Unlock()
		return err
	}
	cmd := h.commands[r.CommandId]
	if cmd == nil || cmd.deviceID != deviceID || cmd.answered {
		h.mu.Unlock()
		return nil
	}
	// WAITING_FOR_AUDIO is interim; a terminal status (DONE or failure) follows.
	final := r.Status != hubv1.CommandStatus_COMMAND_STATUS_WAITING_FOR_AUDIO
	cmd.answered = final
	h.acknowledge(r.CommandId)
	simulated := h.simulated[deviceID]
	h.mu.Unlock()

	if cmd.reply != nil {
		if final {
			cmd.reply <- r
		}
		return nil
	}
	answer := playback.Answer{CommandID: r.CommandId, Message: r.Message, Simulated: simulated}
	switch r.Status {
	case hubv1.CommandStatus_COMMAND_STATUS_DONE:
		answer.Kind = playback.AnswerDone
	case hubv1.CommandStatus_COMMAND_STATUS_WAITING_FOR_AUDIO:
		answer.Kind = playback.AnswerWaiting
	default:
		answer.Kind, answer.Message = playback.AnswerRefused, explain(r)
	}
	h.listener.Answered(answer)
	return nil
}

func explain(r *hubv1.ReportResultRequest) string {
	reason := "The phone could not do it."
	switch r.Status {
	case hubv1.CommandStatus_COMMAND_STATUS_EXPIRED:
		reason = "The phone got it too late and dropped it."
	case hubv1.CommandStatus_COMMAND_STATUS_SUPERSEDED:
		reason = "A newer request replaced it on the phone."
	case hubv1.CommandStatus_COMMAND_STATUS_NOT_ALLOWED:
		reason = "The app isn't allowed to: check its Apple Music permission and the subscription."
	case hubv1.CommandStatus_COMMAND_STATUS_UNAVAILABLE:
		reason = "It isn't available on the phone."
	}
	return cmp.Or(r.Message, reason)
}

func refusal(r *hubv1.ReportResultRequest) error {
	return fault.New(fault.PhoneRefused, "device.ask", "%s", explain(r))
}
