package rpc

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	"github.com/NickAwrist/music-hub/internal/door"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/wire"
)

// handleErrors is the RPC error boundary; services return faults without logging or Connect conversion.
type handleErrors struct{}

func answer(ctx context.Context, procedure string, call func() error) error {
	f := door.Answer(ctx, procedure, func() error {
		err := call()
		var known *fault.Error
		var unread *connect.Error
		switch {
		case ctx.Err() != nil, errors.As(err, &known), !errors.As(err, &unread):
		// Translate Connect stream-read errors into door faults.
		case unread.Code() == connect.CodeResourceExhausted:
			return door.TooBig(procedure, err, maxRequestBytes)
		case unread.Code() == connect.CodeInvalidArgument:
			return door.Unreadable(procedure, err)
		}
		return err
	})
	if f == nil {
		return nil
	}
	return wire.Error(f)
}

func (handleErrors) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, r connect.AnyRequest) (response connect.AnyResponse, err error) {
		err = answer(ctx, r.Spec().Procedure, func() error {
			response, err = next(ctx, r)
			return err
		})
		if err != nil {
			return nil, err
		}
		return response, nil
	}
}

func (handleErrors) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		return answer(ctx, conn.Spec().Procedure, func() error { return next(ctx, conn) })
	}
}

func (handleErrors) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}
