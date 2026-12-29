// Package mcp connects to Model Context Protocol (MCP) servers and exposes
// their tools to agents through a tool.Toolkit.
package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vearne/agentscope-go/pkg/message"
	"github.com/vearne/agentscope-go/pkg/tool"
)

const (
	clientName    = "agentscope-go"
	clientVersion = "1.0.0"
)

// Client is a connected MCP client session.
type Client struct {
	name    string
	session *sdk.ClientSession

	mu     sync.Mutex
	closed bool
}

// StdioConfig configures an MCP server launched as a subprocess.
type StdioConfig struct {
	Command string
	Args    []string
	// Env entries in "KEY=VALUE" form, appended to the current process env.
	Env []string
	Dir string
}

// HTTPConfig configures a remote MCP server.
type HTTPConfig struct {
	URL        string
	Headers    map[string]string
	HTTPClient *http.Client
}

// NewStdioClient launches the MCP server subprocess and connects to it via stdio.
func NewStdioClient(ctx context.Context, name string, cfg StdioConfig) (*Client, error) {
	if cfg.Command == "" {
		return nil, fmt.Errorf("mcp %q: command is required", name)
	}
	cmd := exec.Command(cfg.Command, cfg.Args...)
	if len(cfg.Env) > 0 {
		cmd.Env = append(cmd.Environ(), cfg.Env...)
	}
	cmd.Dir = cfg.Dir
	return Connect(ctx, name, &sdk.CommandTransport{Command: cmd})
}

// NewHTTPClient connects to an MCP server over the Streamable HTTP transport.
func NewHTTPClient(ctx context.Context, name string, cfg HTTPConfig) (*Client, error) {
	if cfg.URL == "" {
		return nil, fmt.Errorf("mcp %q: url is required", name)
	}
	return Connect(ctx, name, &sdk.StreamableClientTransport{
		Endpoint:   cfg.URL,
		HTTPClient: httpClientWithHeaders(cfg.HTTPClient, cfg.Headers),
	})
}

// NewSSEClient connects to an MCP server over the legacy HTTP+SSE transport.
func NewSSEClient(ctx context.Context, name string, cfg HTTPConfig) (*Client, error) {
	if cfg.URL == "" {
		return nil, fmt.Errorf("mcp %q: url is required", name)
	}
	return Connect(ctx, name, &sdk.SSEClientTransport{
		Endpoint:   cfg.URL,
		HTTPClient: httpClientWithHeaders(cfg.HTTPClient, cfg.Headers),
	})
}

// Connect establishes a session over an arbitrary MCP transport.
func Connect(ctx context.Context, name string, transport sdk.Transport) (*Client, error) {
	c := sdk.NewClient(&sdk.Implementation{Name: clientName, Version: clientVersion}, nil)
	session, err := c.Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("connect mcp %q: %w", name, err)
	}
	return &Client{name: name, session: session}, nil
}

// Name returns the client name.
func (c *Client) Name() string { return c.name }

// Session exposes the underlying SDK session for advanced use (resources, prompts).
func (c *Client) Session() *sdk.ClientSession { return c.session }

// Close terminates the session. It is safe to call multiple times.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	return c.session.Close()
}

// ListTools returns all tools exposed by the server, following pagination.
func (c *Client) ListTools(ctx context.Context) ([]*sdk.Tool, error) {
	var tools []*sdk.Tool
	for t, err := range c.session.Tools(ctx, nil) {
		if err != nil {
			return nil, fmt.Errorf("list mcp tools %q: %w", c.name, err)
		}
		tools = append(tools, t)
	}
	return tools, nil
}

// CallTool invokes a tool on the server and converts the result to a ToolResponse.
func (c *Client) CallTool(ctx context.Context, name string, args map[string]interface{}) (*tool.ToolResponse, error) {
	res, err := c.session.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, fmt.Errorf("call mcp tool %q: %w", name, err)
	}
	return convertResult(res), nil
}

type registerConfig struct {
	include map[string]bool
	exclude map[string]bool
	prefix  string
	group   string
}

// RegisterOption customizes RegisterTools.
type RegisterOption func(*registerConfig)

// WithInclude registers only the named tools (server-side names).
func WithInclude(names ...string) RegisterOption {
	return func(c *registerConfig) { c.include = toSet(names) }
}

// WithExclude skips the named tools (server-side names).
func WithExclude(names ...string) RegisterOption {
	return func(c *registerConfig) { c.exclude = toSet(names) }
}

// WithPrefix prepends a prefix to every registered tool name to avoid collisions
// between servers.
func WithPrefix(prefix string) RegisterOption {
	return func(c *registerConfig) { c.prefix = prefix }
}

// WithGroup registers the tools into an existing tool group of the toolkit.
func WithGroup(group string) RegisterOption {
	return func(c *registerConfig) { c.group = group }
}

// RegisterTools lists the server tools and registers them into tk. It returns
// the names under which the tools were registered.
func (c *Client) RegisterTools(ctx context.Context, tk *tool.Toolkit, opts ...RegisterOption) ([]string, error) {
	cfg := &registerConfig{}
	for _, o := range opts {
		o(cfg)
	}

	tools, err := c.ListTools(ctx)
	if err != nil {
		return nil, err
	}

	var registered []string
	for _, t := range tools {
		if cfg.include != nil && !cfg.include[t.Name] {
			continue
		}
		if cfg.exclude[t.Name] {
			continue
		}
		params, err := schemaToMap(t.InputSchema)
		if err != nil {
			return registered, fmt.Errorf("mcp tool %q schema: %w", t.Name, err)
		}
		remoteName := t.Name
		fn := func(ctx context.Context, args map[string]interface{}) (*tool.ToolResponse, error) {
			return c.CallTool(ctx, remoteName, args)
		}
		localName := cfg.prefix + t.Name
		if cfg.group != "" {
			err = tk.RegisterInGroup(localName, t.Description, cfg.group, params, fn)
		} else {
			err = tk.Register(localName, t.Description, params, fn)
		}
		if err != nil {
			return registered, fmt.Errorf("register mcp tool %q: %w", localName, err)
		}
		registered = append(registered, localName)
	}
	return registered, nil
}

func convertResult(res *sdk.CallToolResult) *tool.ToolResponse {
	var blocks []message.ContentBlock
	var texts []string
	textOnly := true
	for _, ct := range res.Content {
		switch v := ct.(type) {
		case *sdk.TextContent:
			texts = append(texts, v.Text)
			blocks = append(blocks, message.NewTextBlock(v.Text))
		case *sdk.ImageContent:
			textOnly = false
			blocks = append(blocks, message.NewImageBlock(
				message.NewBase64Source(v.MIMEType, base64.StdEncoding.EncodeToString(v.Data))))
		case *sdk.AudioContent:
			textOnly = false
			blocks = append(blocks, message.NewAudioBlock(
				message.NewBase64Source(v.MIMEType, base64.StdEncoding.EncodeToString(v.Data))))
		case *sdk.ResourceLink:
			s := fmt.Sprintf("[resource] %s (%s)", v.Name, v.URI)
			texts = append(texts, s)
			blocks = append(blocks, message.NewTextBlock(s))
		case *sdk.EmbeddedResource:
			if v.Resource == nil {
				continue
			}
			s := v.Resource.Text
			if s == "" {
				s = fmt.Sprintf("[resource] %s (%s, %d bytes)", v.Resource.URI, v.Resource.MIMEType, len(v.Resource.Blob))
			}
			texts = append(texts, s)
			blocks = append(blocks, message.NewTextBlock(s))
		}
	}

	if len(res.Content) == 0 && res.StructuredContent != nil {
		if raw, err := json.Marshal(res.StructuredContent); err == nil {
			texts = append(texts, string(raw))
		}
	}

	var resp *tool.ToolResponse
	if textOnly {
		resp = tool.NewToolResponse(strings.Join(texts, "\n"))
	} else {
		resp = tool.NewContentBlockResponse(blocks)
	}
	resp.IsError = res.IsError
	if res.StructuredContent != nil {
		resp.Metadata = map[string]interface{}{"structured_content": res.StructuredContent}
	}
	return resp
}

func schemaToMap(schema any) (map[string]interface{}, error) {
	if schema == nil {
		return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}, nil
	}
	if m, ok := schema.(map[string]interface{}); ok {
		return m, nil
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}
	var m map[string]interface{}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func toSet(names []string) map[string]bool {
	s := make(map[string]bool, len(names))
	for _, n := range names {
		s[n] = true
	}
	return s
}

type headerTransport struct {
	base    http.RoundTripper
	headers map[string]string
}

func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	return t.base.RoundTrip(req)
}

func httpClientWithHeaders(c *http.Client, headers map[string]string) *http.Client {
	if len(headers) == 0 {
		return c
	}
	if c == nil {
		c = &http.Client{}
	}
	base := c.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	clone := *c
	clone.Transport = &headerTransport{base: base, headers: headers}
	return &clone
}
