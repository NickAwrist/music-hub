// Package fault defines structured errors and centralized logging for Music Hub.
package fault

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
)

// Reason identifies a failure category and matches ErrorReason numbering in hub.proto.
// A Reason works as a target for errors.Is.
type Reason int

const (
	Internal Reason = iota + 1
	Canceled
	Timeout
	InvalidRequest
	NotFound
	Ambiguous
	AlreadyExists
	NotReady
	Unauthenticated
	Forbidden
	PairingCodeRejected
	TooManyTries
	PhoneAsleep
	PhoneNoAnswer
	PhoneRefused
	PhoneUnsupported
	PhoneStreamEnded
	SearchUnavailable
	HubUnreachable
)

var reasons = map[Reason]struct {
	name      string
	retryable bool
}{
	Internal:            {"INTERNAL", false},
	Canceled:            {"CANCELED", false},
	Timeout:             {"TIMEOUT", true},
	InvalidRequest:      {"INVALID_REQUEST", false},
	NotFound:            {"NOT_FOUND", false},
	Ambiguous:           {"AMBIGUOUS", false},
	AlreadyExists:       {"ALREADY_EXISTS", false},
	NotReady:            {"NOT_READY", false},
	Unauthenticated:     {"UNAUTHENTICATED", false},
	Forbidden:           {"FORBIDDEN", false},
	PairingCodeRejected: {"PAIRING_CODE_REJECTED", false},
	TooManyTries:        {"TOO_MANY_TRIES", true},
	PhoneAsleep:         {"PHONE_ASLEEP", true},
	PhoneNoAnswer:       {"PHONE_NO_ANSWER", true},
	PhoneRefused:        {"PHONE_REFUSED", false},
	PhoneUnsupported:    {"PHONE_UNSUPPORTED", false},
	PhoneStreamEnded:    {"PHONE_STREAM_ENDED", true},
	SearchUnavailable:   {"SEARCH_UNAVAILABLE", true},
	HubUnreachable:      {"HUB_UNREACHABLE", true},
}

// Known reports whether r is a defined Reason.
func (r Reason) Known() bool { _, ok := reasons[r]; return ok }

// String returns the ErrorReason suffix without its proto prefix.
func (r Reason) String() string { return reasons[r].name }

// Error implements the error interface so Reason values work with errors.Is.
func (r Reason) Error() string { return r.String() }

// Error carries a Reason, an operation name for logs, a user-facing Message, and an optional Cause.
type Error struct {
	Reason  Reason
	Op      string
	Message string // Never include keys or pairing codes.
	Cause   error  // Logged only; not sent to callers.
}

// New constructs an Error with no underlying cause.
func New(r Reason, op, format string, args ...any) *Error {
	return &Error{Reason: r, Op: op, Message: fmt.Sprintf(format, args...)}
}

// Wrap constructs an Error wrapping cause.
func Wrap(r Reason, op string, cause error, format string, args ...any) *Error {
	return &Error{Reason: r, Op: op, Message: fmt.Sprintf(format, args...), Cause: cause}
}

// Error formats the full error for logs.
func (e *Error) Error() string {
	s := e.Op + ": " + e.Message
	if e.Cause != nil {
		s += " (" + e.Cause.Error() + ")"
	}
	return s
}

func (e *Error) Unwrap() error { return e.Cause }

func (e *Error) Is(target error) bool {
	r, ok := target.(Reason)
	return ok && r == e.Reason
}

// Retryable reports whether retrying the same request unchanged may succeed.
func (e *Error) Retryable() bool { return reasons[e.Reason].retryable }

// From converts err to *Error, mapping context errors and unexpected failures to Canceled, Timeout, or Internal.
func From(op string, err error) *Error {
	var f *Error
	switch {
	case errors.As(err, &f):
		return f
	case errors.Is(err, context.Canceled):
		return Wrap(Canceled, op, err, "The request was cancelled.")
	case errors.Is(err, context.DeadlineExceeded):
		return Wrap(Timeout, op, err, "The request ran out of time.")
	default:
		return Wrap(Internal, op, err, "Something went wrong in the hub; its log says what.")
	}
}

// Handle logs err once at the boundary and returns it as *Error.
func Handle(op string, err error) *Error {
	f := From(op, err)
	level := slog.LevelWarn
	switch f.Reason {
	case Internal:
		level = slog.LevelError
	case Canceled:
		level = slog.LevelInfo
	}
	slog.Log(context.Background(), level, "failed", "during", op, "reason", f.Reason.String(), "error", err)
	return f
}

// Recovered converts a recovered panic value into an *Error with stack trace.
func Recovered(op string, panicked any) error {
	return From(op, fmt.Errorf("panic: %v\n%s", panicked, debug.Stack()))
}

// Go runs work in a goroutine, recovering panics and logging any error through Handle.
func Go(op string, work func() error) {
	go func() {
		defer func() {
			if p := recover(); p != nil {
				Handle(op, Recovered(op, p))
			}
		}()
		if err := work(); err != nil {
			Handle(op, err)
		}
	}()
}
