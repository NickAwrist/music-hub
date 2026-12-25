package wire

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/connect"

	hubv1 "github.com/NickAwrist/music-hub/gen/hub/v1"
	"github.com/NickAwrist/music-hub/internal/fault"
)

// Verify every proto ErrorReason maps to a Connect code, retryability flag, and round-trips through Fault.
func TestEveryReason(t *testing.T) {
	want := map[hubv1.ErrorReason]struct {
		code      connect.Code
		retryable bool
	}{
		hubv1.ErrorReason_ERROR_REASON_INTERNAL:              {connect.CodeInternal, false},
		hubv1.ErrorReason_ERROR_REASON_CANCELED:              {connect.CodeCanceled, false},
		hubv1.ErrorReason_ERROR_REASON_TIMEOUT:               {connect.CodeDeadlineExceeded, true},
		hubv1.ErrorReason_ERROR_REASON_INVALID_REQUEST:       {connect.CodeInvalidArgument, false},
		hubv1.ErrorReason_ERROR_REASON_NOT_FOUND:             {connect.CodeNotFound, false},
		hubv1.ErrorReason_ERROR_REASON_AMBIGUOUS:             {connect.CodeInvalidArgument, false},
		hubv1.ErrorReason_ERROR_REASON_ALREADY_EXISTS:        {connect.CodeAlreadyExists, false},
		hubv1.ErrorReason_ERROR_REASON_NOT_READY:             {connect.CodeFailedPrecondition, false},
		hubv1.ErrorReason_ERROR_REASON_UNAUTHENTICATED:       {connect.CodeUnauthenticated, false},
		hubv1.ErrorReason_ERROR_REASON_FORBIDDEN:             {connect.CodePermissionDenied, false},
		hubv1.ErrorReason_ERROR_REASON_PAIRING_CODE_REJECTED: {connect.CodePermissionDenied, false},
		hubv1.ErrorReason_ERROR_REASON_TOO_MANY_TRIES:        {connect.CodeResourceExhausted, true},
		hubv1.ErrorReason_ERROR_REASON_PHONE_ASLEEP:          {connect.CodeFailedPrecondition, true},
		hubv1.ErrorReason_ERROR_REASON_PHONE_NO_ANSWER:       {connect.CodeDeadlineExceeded, true},
		hubv1.ErrorReason_ERROR_REASON_PHONE_REFUSED:         {connect.CodeAborted, false},
		hubv1.ErrorReason_ERROR_REASON_PHONE_UNSUPPORTED:     {connect.CodeUnimplemented, false},
		hubv1.ErrorReason_ERROR_REASON_PHONE_STREAM_ENDED:    {connect.CodeUnavailable, true},
		hubv1.ErrorReason_ERROR_REASON_SEARCH_UNAVAILABLE:    {connect.CodeUnavailable, true},
		hubv1.ErrorReason_ERROR_REASON_HUB_UNREACHABLE:       {connect.CodeUnavailable, true},
	}
	values := hubv1.ErrorReason(0).Descriptor().Values()
	for i := range values.Len() {
		number := hubv1.ErrorReason(values.Get(i).Number())
		if number == 0 {
			continue
		}
		t.Run(number.String(), func(t *testing.T) {
			expected, listed := want[number]
			reason := fault.Reason(number)
			if !listed || "ERROR_REASON_"+reason.String() != number.String() {
				t.Fatalf("listed here: %v; called %q in Go", listed, reason)
			}
			sent := Error(fault.Wrap(reason, "secret-op", errors.New("secret-cause"), "A sentence."))
			if sent.Code() != expected.code || len(sent.Details()) != 1 {
				t.Fatalf("%v with %d details", sent.Code(), len(sent.Details()))
			}
			detail, err := sent.Details()[0].Value()
			if err != nil {
				t.Fatal(err)
			}
			info := detail.(*hubv1.ErrorInfo)
			if info.Reason != number || info.Message != "A sentence." || info.Retryable != expected.retryable {
				t.Errorf("%v", info)
			}
			if strings.Contains(sent.Error()+info.String(), "secret") {
				t.Error("the operation or the cause got out")
			}
			if back := Fault("", fmt.Errorf("call: %w", sent)); back.Reason != reason || back.Message != "A sentence." {
				t.Errorf("read back as %v %q", back.Reason, back.Message)
			}
		})
	}
	if fault.Reason(values.Len()).Known() {
		t.Error("Go has a reason that the contract lacks")
	}
}

func TestErrorsWithoutInfo(t *testing.T) {
	for code, want := range map[connect.Code]fault.Reason{
		connect.CodeUnavailable:      fault.HubUnreachable,
		connect.CodeDeadlineExceeded: fault.Timeout,
		connect.CodeCanceled:         fault.Canceled,
		connect.CodeUnknown:          fault.Internal,
	} {
		if f := Fault("http://hub", connect.NewError(code, errors.New("no"))); f.Reason != want {
			t.Errorf("%v became %v", code, f.Reason)
		}
	}
	if f := Fault("", Error(fault.New(fault.Reason(999), "op", "From a newer hub."))); f.Reason != fault.Internal || f.Message != "From a newer hub." {
		t.Errorf("%v %q", f.Reason, f.Message)
	}
}
