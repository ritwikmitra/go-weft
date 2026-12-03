package mcp_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/mcp"
	"github.com/ritwikmitra/go-weft/transport"
)

// greet answers {"name": n} with "Hello, n!" and fails without a name.
func greet(_ context.Context, in *structpb.Struct) (*wrapperspb.StringValue, error) {
	name := in.GetFields()["name"].GetStringValue()
	if name == "" {
		return nil, weft.NewError(weft.CodeInvalidArgument, "NAME_REQUIRED", "name is required")
	}
	return wrapperspb.String("Hello, " + name + "!"), nil
}

func TestToolCallThroughMiddleware(t *testing.T) {
	var kinds []transport.Kind
	var auth []string
	seen := func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			tr, _ := transport.FromServerContext(ctx)
			kinds = append(kinds, tr.Kind())
			auth = append(auth, tr.RequestHeader().Get("Authorization"))
			return next(ctx, req)
		}
	}
	tool := mcp.Tool{Name: "greet", Description: "Greets.", Operation: "/test.Greeter/Greet", InputSchema: `{"type":"object","properties":{"name":{"type":"string"}}}`,
		New: func() proto.Message { return new(structpb.Struct) }, Handler: weft.Handler(func(ctx context.Context, req any) (any, error) {
			return greet(ctx, req.(*structpb.Struct))
		})}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := mcp.NewServer(mcp.Config{}, []mcp.Tool{tool}, mcp.Middleware(seen), mcp.Listener(lis), mcp.Name("test", "v1"))
	go func() { _ = srv.Start(context.Background()) }()
	defer func() { _ = srv.Stop(context.Background()) }()

	ctx := context.Background()
	client := &http.Client{Transport: bearer{"Bearer t0ken"}}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "t"}, nil).Connect(ctx,
		&sdk.StreamableClientTransport{Endpoint: "http://" + lis.Addr().String() + "/mcp", HTTPClient: client}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	call := func(args any) (*sdk.CallToolResult, string) {
		res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "greet", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return res, res.Content[0].(*sdk.TextContent).Text
	}
	if res, text := call(map[string]any{"name": "Ada"}); res.IsError || text != `"Hello, Ada!"` || res.StructuredContent != nil {
		t.Fatalf("%v %s", res.IsError, text)
	}
	if res, text := call(map[string]any{}); !res.IsError || !strings.Contains(text, `"reason":"NAME_REQUIRED"`) {
		t.Fatalf("%v %s", res.IsError, text)
	}
	if len(kinds) != 2 || kinds[0] != transport.KindMCP || auth[0] != "Bearer t0ken" {
		t.Fatalf("middleware saw kinds %v, Authorization %q", kinds, auth)
	}
}

// bearer adds an Authorization header to every request.
type bearer struct{ value string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", b.value)
	return http.DefaultTransport.RoundTrip(r)
}

func TestCrossOriginRequestRefused(t *testing.T) {
	h := mcp.NewServer(mcp.Config{}, nil).Handler()
	r := httptest.NewRequest(http.MethodPost, "http://svc:9092/mcp", strings.NewReader(`{}`))
	r.Header.Set("Origin", "https://evil.example")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin POST: status %d, want 403", w.Code)
	}
}
