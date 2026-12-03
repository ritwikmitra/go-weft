package mcp

import (
	"context"
	"encoding/json"
	"net/http"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/transport"
)

var (
	unmarshal = protojson.UnmarshalOptions{DiscardUnknown: true}
	marshal   = protojson.MarshalOptions{}
)

// sdkTool describes t to the MCP SDK.
func (t Tool) sdkTool() *sdk.Tool {
	return &sdk.Tool{
		Name: t.Name, Description: t.Description, InputSchema: json.RawMessage(t.InputSchema),
		Annotations: &sdk.ToolAnnotations{IdempotentHint: t.Idempotent},
	}
}

// call returns the handler of tool t: decode the arguments into a request
// message, run the middleware chain and the method, and return the reply
// as JSON. A failed call is a tool error (IsError) carrying the weft code
// and reason, so the agent can act on it; it is never a protocol error.
func (s *Server) call(t Tool) sdk.ToolHandler {
	h := s.chain(t.Handler)
	return func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		in := t.New()
		if args := req.Params.Arguments; len(args) > 0 {
			if err := unmarshal.Unmarshal(args, in); err != nil {
				return toolError(weft.Errorf(weft.CodeInvalidArgument, "BAD_ARGUMENTS", "%s: %v (WEFT1201)", t.Name, err)), nil
			}
		}
		ctx = transport.NewServerContext(ctx, &mcpTransport{op: t.Operation, req: requestHeader(req), reply: http.Header{}})
		out, err := h(ctx, in)
		if err != nil {
			return toolError(err), nil
		}
		b, err := marshal.Marshal(out.(proto.Message))
		if err != nil {
			return toolError(err), nil
		}
		res := &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(b)}}}
		if len(b) > 0 && b[0] == '{' { // structured content must be an object
			res.StructuredContent = json.RawMessage(b)
		}
		return res, nil
	}
}

// requestHeader is the header of the HTTP request that carried the tool
// call, so middleware such as authn.Middleware reads its credential the
// same way as for HTTP and gRPC requests.
func requestHeader(req *sdk.CallToolRequest) http.Header {
	if req.Extra == nil || req.Extra.Header == nil {
		return http.Header{}
	}
	return req.Extra.Header
}

// toolError reports err to the agent as {"code", "reason", "message"}.
func toolError(err error) *sdk.CallToolResult {
	e := weft.FromError(err)
	b, _ := json.Marshal(map[string]string{"code": e.Code.String(), "reason": e.Reason, "message": e.Message}) // strings always marshal
	return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: string(b)}}}
}

// mcpTransport tells middleware that a request is a tool call.
type mcpTransport struct {
	op         string
	req, reply http.Header
}

func (t *mcpTransport) Kind() transport.Kind            { return transport.KindMCP }
func (t *mcpTransport) Operation() string               { return t.op }
func (t *mcpTransport) RequestHeader() transport.Header { return t.req }
func (t *mcpTransport) ReplyHeader() transport.Header   { return t.reply }
