package wire

import (
	"errors"
	"fmt"

	"connectrpc.com/connect"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/fault"
)

var codes = map[fault.Reason]connect.Code{
	fault.Internal:            connect.CodeInternal,
	fault.Canceled:            connect.CodeCanceled,
	fault.Timeout:             connect.CodeDeadlineExceeded,
	fault.InvalidRequest:      connect.CodeInvalidArgument,
	fault.NotFound:            connect.CodeNotFound,
	fault.Ambiguous:           connect.CodeInvalidArgument,
	fault.AlreadyExists:       connect.CodeAlreadyExists,
	fault.NotReady:            connect.CodeFailedPrecondition,
	fault.Unauthenticated:     connect.CodeUnauthenticated,
	fault.Forbidden:           connect.CodePermissionDenied,
	fault.PairingCodeRejected: connect.CodePermissionDenied,
	fault.TooManyTries:        connect.CodeResourceExhausted,
	fault.PhoneAsleep:         connect.CodeFailedPrecondition,
	fault.PhoneNoAnswer:       connect.CodeDeadlineExceeded,
	fault.PhoneRefused:        connect.CodeAborted,
	fault.PhoneUnsupported:    connect.CodeUnimplemented,
	fault.PhoneStreamEnded:    connect.CodeUnavailable,
	fault.SearchUnavailable:   connect.CodeUnavailable,
	fault.HubUnreachable:      connect.CodeUnavailable,
}

// ErrorInfo converts f to its protobuf wire representation, omitting Op and Cause.
func ErrorInfo(f *fault.Error) *hubv1.ErrorInfo {
	return &hubv1.ErrorInfo{
		Reason:    hubv1.ErrorReason(f.Reason),
		Message:   f.Message,
		Retryable: f.Retryable(),
	}
}

// Failure is the JSON error payload used by the CLI and MCP connector.
type Failure struct {
	Error     string `json:"error"`
	Reason    string `json:"reason"`
	Retryable bool   `json:"retryable"`
}

func NewFailure(f *fault.Error) Failure {
	info := ErrorInfo(f)
	return Failure{info.Message, info.Reason.String(), info.Retryable}
}

// Error converts f to a Connect error with an attached ErrorInfo detail.
func Error(f *fault.Error) *connect.Error {
	code, ok := codes[f.Reason]
	if !ok {
		code = connect.CodeInternal
	}
	out := connect.NewError(code, errors.New(f.Message))
	if detail, err := connect.NewErrorDetail(ErrorInfo(f)); err == nil {
		out.AddDetail(detail)
	}
	return out
}

// Fault converts a client-side or Connect error into a *fault.Error.
func Fault(url string, err error) *fault.Error {
	var own *fault.Error
	if errors.As(err, &own) {
		return own
	}
	var failed *connect.Error
	if !errors.As(err, &failed) {
		f := fault.From("client", err)
		if f.Reason == fault.Internal {
			f.Message = fmt.Sprintf("That failed: %s.", err)
		}
		return f
	}
	for _, detail := range failed.Details() {
		value, err := detail.Value()
		if err != nil {
			continue
		}
		if info, ok := value.(*hubv1.ErrorInfo); ok {
			reason := fault.Reason(info.Reason)
			if !reason.Known() { // Unknown reason from a newer server version.
				reason = fault.Internal
			}
			return fault.Wrap(reason, "hub", failed, "%s", info.Message)
		}
	}
	switch failed.Code() {
	case connect.CodeCanceled:
		return fault.Wrap(fault.Canceled, "client", failed, "The request was cancelled.")
	case connect.CodeDeadlineExceeded:
		return fault.Wrap(fault.Timeout, "client", failed, "The hub took too long to answer.")
	case connect.CodeUnavailable:
		return fault.Wrap(fault.HubUnreachable, "client", failed, "The hub isn't answering at %s. Is hubd running?", url)
	default:
		return fault.Wrap(fault.Internal, "client", failed, "What answered at %s didn't behave like the hub: %s.", url, failed.Message())
	}
}
