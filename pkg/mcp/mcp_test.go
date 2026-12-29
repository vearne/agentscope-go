package mcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vearne/agentscope-go/pkg/message"
	"github.com/vearne/agentscope-go/pkg/tool"
)

type addArgs struct {
	A int `json:"a" jsonschema:"first number"`
	B int `json:"b" jsonschema:"second number"`
}

func newTestServer() *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: "test", Version: "0.1"}, nil)
	sdk.AddTool(s, &sdk.Tool{Name: "add", Description: "add two numbers"},
		func(_ context.Context, _ *sdk.CallToolRequest, in addArgs) (*sdk.CallToolResult, any, error) {
			return &sdk.CallToolResult{
				Content: []sdk.Content{&sdk.TextContent{Text: fmt.Sprintf("%d", in.A+in.B)}},
			}, nil, nil
		})
	sdk.AddTool(s, &sdk.Tool{Name: "image", Description: "return an image"},
		func(_ context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, any, error) {
			return &sdk.CallToolResult{
				Content: []sdk.Content{
					&sdk.TextContent{Text: "here"},
					&sdk.ImageContent{Data: []byte("png"), MIMEType: "image/png"},
				},
			}, nil, nil
		})
	sdk.AddTool(s, &sdk.Tool{Name: "fail", Description: "always fails"},
		func(_ context.Context, _ *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, any, error) {
			return &sdk.CallToolResult{
				IsError: true,
				Content: []sdk.Content{&sdk.TextContent{Text: "boom"}},
			}, nil, nil
		})
	return s
}

func connectInMemory(t *testing.T) *Client {
	t.Helper()
	ctx := context.Background()
	serverT, clientT := sdk.NewInMemoryTransports()
	ss, err := newTestServer().Connect(ctx, serverT, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })

	c, err := Connect(ctx, "test", clientT)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestClient_RegisterAndExecute(t *testing.T) {
	ctx := context.Background()
	c := connectInMemory(t)

	tk := tool.NewToolkit()
	names, err := c.RegisterTools(ctx, tk, WithPrefix("m_"), WithExclude("fail"))
	if err != nil {
		t.Fatalf("RegisterTools: %v", err)
	}
	if len(names) != 2 {
		t.Fatalf("expected 2 tools, got %v", names)
	}
	if !tk.HasTool("m_add") || tk.HasTool("m_fail") {
		t.Fatalf("unexpected tool set: %v", tk.GetToolNames())
	}

	var addSchema map[string]interface{}
	for _, s := range tk.GetSchemas() {
		if s.Function.Name == "m_add" {
			addSchema = s.Function.Parameters
		}
	}
	props, _ := addSchema["properties"].(map[string]interface{})
	if _, ok := props["a"]; !ok {
		t.Fatalf("schema missing property a: %v", addSchema)
	}

	resp, err := tk.Execute(ctx, "m_add", map[string]interface{}{"a": 2, "b": 3})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if resp.Content != "5" || resp.IsError {
		t.Fatalf("unexpected response: %+v", resp)
	}

	resp, err = tk.Execute(ctx, "m_image", map[string]interface{}{})
	if err != nil {
		t.Fatalf("Execute image: %v", err)
	}
	blocks, ok := resp.Content.([]message.ContentBlock)
	if !ok || len(blocks) != 2 || !message.IsImageBlock(blocks[1]) {
		t.Fatalf("expected text+image blocks, got %#v", resp.Content)
	}
}

func TestClient_ErrorResultAndInclude(t *testing.T) {
	ctx := context.Background()
	c := connectInMemory(t)

	tk := tool.NewToolkit()
	if err := tk.CreateToolGroup("remote", "remote tools", true, ""); err != nil {
		t.Fatal(err)
	}
	names, err := c.RegisterTools(ctx, tk, WithInclude("fail"), WithGroup("remote"))
	if err != nil {
		t.Fatalf("RegisterTools: %v", err)
	}
	if len(names) != 1 || names[0] != "fail" {
		t.Fatalf("unexpected names: %v", names)
	}
	resp, err := tk.Execute(ctx, "fail", nil)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !resp.IsError || resp.Content != "boom" {
		t.Fatalf("expected error result, got %+v", resp)
	}
}

func TestNewHTTPClient(t *testing.T) {
	ctx := context.Background()
	server := newTestServer()
	var gotHeader string
	handler := sdk.NewStreamableHTTPHandler(func(r *http.Request) *sdk.Server {
		gotHeader = r.Header.Get("X-Token")
		return server
	}, nil)
	ts := httptest.NewServer(handler)
	defer ts.Close()

	c, err := NewHTTPClient(ctx, "http", HTTPConfig{URL: ts.URL, Headers: map[string]string{"X-Token": "abc"}})
	if err != nil {
		t.Fatalf("NewHTTPClient: %v", err)
	}
	defer func() { _ = c.Close() }()

	resp, err := c.CallTool(ctx, "add", map[string]interface{}{"a": 1, "b": 1})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if resp.Content != "2" {
		t.Fatalf("unexpected: %+v", resp)
	}
	if gotHeader != "abc" {
		t.Fatalf("custom header not sent, got %q", gotHeader)
	}
}

func TestNewStdioClient_Validation(t *testing.T) {
	if _, err := NewStdioClient(context.Background(), "x", StdioConfig{}); err == nil {
		t.Fatal("expected error for empty command")
	}
	if _, err := NewHTTPClient(context.Background(), "x", HTTPConfig{}); err == nil {
		t.Fatal("expected error for empty url")
	}
}
