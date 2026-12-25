package connector

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/NickAwrist/music-hub/internal/door"
	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/wire"
)

func failed(f *fault.Error) *mcp.CallToolResult {
	text, err := json.Marshal(wire.NewFailure(f))
	if err != nil {
		text = []byte(f.Message)
	}
	r := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}
	r.SetError(f)
	return r
}

// catchErrors normalizes protocol-level MCP rejections and schema errors through door.Answer.
func catchErrors(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, r mcp.Request) (mcp.Result, error) {
		result, err := next(ctx, method, r)
		if err != nil {
			f := door.Answer(ctx, "mcp."+method, func() error {
				var refused *jsonrpc.Error
				if errors.As(err, &refused) && refused.Code != jsonrpc.CodeInternalError {
					return fault.Wrap(fault.InvalidRequest, "mcp", err, "The hub can't do that: %s.", refused.Message)
				}
				return err
			})
			code := int64(jsonrpc.CodeInternalError)
			var refused *jsonrpc.Error
			if errors.As(err, &refused) {
				code = refused.Code
			}
			return nil, &jsonrpc.Error{Code: code, Message: f.Message}
		}
		called, ok := result.(*mcp.CallToolResult)
		if !ok || called.GetError() == nil {
			return result, nil
		}
		var known *fault.Error
		if errors.As(called.GetError(), &known) {
			return result, nil // Already handled inside the tool wrapper.
		}
		return failed(door.Answer(ctx, "mcp."+method, func() error {
			return fault.Wrap(fault.InvalidRequest, "mcp", called.GetError(), "The tool can't take that: %s.", called.GetError())
		})), nil
	}
}
