package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/vearne/agentscope-go/pkg/message"
	"github.com/vearne/agentscope-go/pkg/model"
	"github.com/vearne/agentscope-go/pkg/tool"
)

// recordingModel returns scripted responses and records each request.
type recordingModel struct {
	name      string
	responses []*model.ChatResponse
	err       error

	mu       sync.Mutex
	calls    int
	opts     []model.CallOption
	messages [][]model.FormattedMessage
}

func (m *recordingModel) Call(_ context.Context, msgs []model.FormattedMessage, opts ...model.CallOption) (*model.ChatResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var opt model.CallOption
	if len(opts) > 0 {
		opt = opts[0]
	}
	m.opts = append(m.opts, opt)
	m.messages = append(m.messages, msgs)
	if m.err != nil {
		return nil, m.err
	}
	if m.calls >= len(m.responses) {
		return nil, fmt.Errorf("no more mock responses")
	}
	resp := m.responses[m.calls]
	m.calls++
	return resp, nil
}

func (m *recordingModel) Stream(ctx context.Context, msgs []model.FormattedMessage, opts ...model.CallOption) (<-chan model.ChatResponse, error) {
	resp, err := m.Call(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	ch := make(chan model.ChatResponse, 1)
	ch <- *resp
	close(ch)
	return ch, nil
}

func (m *recordingModel) ModelName() string {
	if m.name == "" {
		return "recording"
	}
	return m.name
}
func (m *recordingModel) IsStream() bool { return false }

func lastMsgText(msgs []model.FormattedMessage) string {
	if len(msgs) == 0 {
		return ""
	}
	s, _ := msgs[len(msgs)-1]["content"].(string)
	return s
}

func textResp(text string) *model.ChatResponse {
	return model.NewChatResponse([]message.ContentBlock{message.NewTextBlock(text)})
}

func toolResp(id, name string, input map[string]interface{}) *model.ChatResponse {
	return model.NewChatResponse([]message.ContentBlock{message.NewToolUseBlock(id, name, input)})
}

func TestMiddleware_OrderAndInterception(t *testing.T) {
	m := &recordingModel{responses: []*model.ChatResponse{
		toolResp("t1", "echo", map[string]interface{}{"text": "hi"}),
		textResp("done"),
	}}
	tk := tool.NewToolkit()
	_ = tk.Register("echo", "echo", map[string]interface{}{"type": "object"},
		func(_ context.Context, args map[string]interface{}) (*tool.ToolResponse, error) {
			return tool.NewToolResponse(fmt.Sprint(args["text"])), nil
		})

	var order []string
	record := func(s string) {
		order = append(order, s)
	}
	mw := func(name string) Middleware {
		return Middleware{
			Name: name,
			Reply: func(ctx context.Context, ag AgentBase, msg *message.Msg, next ReplyHandler) (*message.Msg, error) {
				record(name + ":reply")
				return next(ctx, msg)
			},
			Model: func(ctx context.Context, req *ModelRequest, next ModelHandler) (*model.ChatResponse, error) {
				record(fmt.Sprintf("%s:model:%d", name, req.Iteration))
				return next(ctx, req)
			},
			Tool: func(ctx context.Context, req *ToolRequest, next ToolHandler) (*tool.ToolResponse, error) {
				record(name + ":tool:" + req.Name)
				resp, err := next(ctx, req)
				if err == nil {
					resp.Content = fmt.Sprintf("%v!", resp.Content)
				}
				return resp, err
			},
		}
	}

	ag := NewReActAgent(
		WithReActModel(m),
		WithReActFormatter(&mockFormatter{}),
		WithReActToolkit(tk),
		WithReActMiddleware(mw("a"), mw("b")),
	)
	resp, err := ag.Reply(context.Background(), message.NewMsg("user", "hello", "user"))
	if err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if resp.GetTextContent() != "done" {
		t.Fatalf("unexpected reply: %q", resp.GetTextContent())
	}

	want := []string{"a:reply", "b:reply", "a:model:0", "b:model:0", "a:tool:echo", "b:tool:echo", "a:model:1", "b:model:1"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("order mismatch:\n got %v\nwant %v", order, want)
	}

	var toolOutput interface{}
	for _, msg := range ag.Memory().GetMessages() {
		for _, b := range msg.Content {
			if message.IsToolResultBlock(b) {
				toolOutput = message.GetBlockToolResultOutput(b)
			}
		}
	}
	if toolOutput != "hi!!" {
		t.Fatalf("tool middleware should post-process output twice, got %v", toolOutput)
	}
}

func TestMiddleware_ReplyShortCircuit(t *testing.T) {
	m := &recordingModel{}
	ag := NewReActAgent(
		WithReActModel(m),
		WithReActFormatter(&mockFormatter{}),
		WithReActMiddleware(Middleware{
			Reply: func(_ context.Context, _ AgentBase, _ *message.Msg, _ ReplyHandler) (*message.Msg, error) {
				return message.NewMsg("cache", "cached", "assistant"), nil
			},
		}),
	)
	resp, err := ag.Reply(context.Background(), message.NewMsg("user", "q", "user"))
	if err != nil || resp.GetTextContent() != "cached" {
		t.Fatalf("unexpected: %v %v", resp, err)
	}
	if m.calls != 0 {
		t.Fatalf("model should not be called, got %d", m.calls)
	}
}

type weather struct {
	City        string   `json:"city" description:"city name"`
	Temperature float64  `json:"temperature"`
	Condition   string   `json:"condition" enum:"sunny,rainy"`
	Tags        []string `json:"tags,omitempty"`
}

func TestReplyStructured_DirectCall(t *testing.T) {
	m := &recordingModel{responses: []*model.ChatResponse{
		model.NewChatResponse([]message.ContentBlock{
			message.NewTextBlock("Here is the weather."),
			message.NewToolUseBlock("s1", StructuredOutputToolName, map[string]interface{}{
				"city": "Beijing", "temperature": 21.5, "condition": "sunny",
			}),
		}),
	}}
	ag := NewReActAgent(WithReActModel(m), WithReActFormatter(&mockFormatter{}))

	var out weather
	resp, err := ag.ReplyStructured(context.Background(), message.NewMsg("user", "weather?", "user"), &out)
	if err != nil {
		t.Fatalf("ReplyStructured: %v", err)
	}
	if out.City != "Beijing" || out.Temperature != 21.5 || out.Condition != "sunny" {
		t.Fatalf("unexpected output: %+v", out)
	}
	if resp.GetTextContent() != "Here is the weather." {
		t.Fatalf("unexpected text: %q", resp.GetTextContent())
	}
	raw, ok := resp.Metadata[StructuredOutputMetadataKey].(map[string]interface{})
	if !ok || raw["city"] != "Beijing" {
		t.Fatalf("metadata missing structured output: %v", resp.Metadata)
	}

	opt := m.opts[0]
	if !hasToolSchema(opt.Tools, StructuredOutputToolName) || opt.ToolChoice != "auto" {
		t.Fatalf("structured tool not offered: %+v", opt)
	}
	params := opt.Tools[0].Function.Parameters
	props := params["properties"].(map[string]interface{})
	cond := props["condition"].(map[string]interface{})
	if len(cond["enum"].([]interface{})) != 2 {
		t.Fatalf("enum not in schema: %v", cond)
	}
	tags := props["tags"].(map[string]interface{})
	if tags["type"] != "array" || tags["items"] == nil {
		t.Fatalf("array schema missing items: %v", tags)
	}
}

func TestReplyStructured_ForceAndRetry(t *testing.T) {
	m := &recordingModel{responses: []*model.ChatResponse{
		textResp("It is sunny in Paris."),
		toolResp("s1", StructuredOutputToolName, map[string]interface{}{"city": "Paris"}),
		toolResp("s2", StructuredOutputToolName, map[string]interface{}{
			"city": "Paris", "temperature": "hot", "condition": "sunny",
		}),
		toolResp("s3", StructuredOutputToolName, map[string]interface{}{
			"city": "Paris", "temperature": 30, "condition": "sunny",
		}),
	}}
	ag := NewReActAgent(WithReActModel(m), WithReActFormatter(&mockFormatter{}))

	var out weather
	resp, err := ag.ReplyStructured(context.Background(), message.NewMsg("user", "weather?", "user"), &out)
	if err != nil {
		t.Fatalf("ReplyStructured: %v", err)
	}
	if out.Temperature != 30 {
		t.Fatalf("unexpected output: %+v", out)
	}
	if m.calls != 4 {
		t.Fatalf("expected 4 model calls, got %d", m.calls)
	}
	if m.opts[1].ToolChoice != StructuredOutputToolName {
		t.Fatalf("second call should force structured tool, got %q", m.opts[1].ToolChoice)
	}
	if !strings.Contains(lastMsgText(m.messages[1]), StructuredOutputToolName) {
		t.Fatalf("hint not sent: %v", m.messages[1])
	}
	if !strings.Contains(resp.GetTextContent(), `"city":"Paris"`) || resp.Metadata[StructuredOutputMetadataKey] == nil {
		t.Fatalf("unexpected final message: %q %v", resp.GetTextContent(), resp.Metadata)
	}

	var errCount int
	for _, msg := range ag.Memory().GetMessages() {
		for _, b := range msg.Content {
			if message.IsToolResultBlock(b) && message.GetBlockToolResultIsError(b) {
				errCount++
			}
		}
		if strings.Contains(msg.GetTextContent(), "system-reminder") {
			t.Fatalf("hint must not be persisted in memory")
		}
	}
	if errCount != 2 {
		t.Fatalf("expected 2 validation errors returned to model, got %d", errCount)
	}
}

func TestReplyStructured_NotGenerated(t *testing.T) {
	m := &recordingModel{responses: []*model.ChatResponse{textResp("a"), textResp("b")}}
	ag := NewReActAgent(WithReActModel(m), WithReActFormatter(&mockFormatter{}), WithReActMaxIters(2))
	var out weather
	if _, err := ag.ReplyStructured(context.Background(), message.NewMsg("user", "q", "user"), &out); err == nil {
		t.Fatal("expected error when structured output is never generated")
	}
	if _, err := ag.ReplyStructured(context.Background(), nil, out); err == nil {
		t.Fatal("expected error for non-pointer target")
	}
}

func TestTokenBudgetMiddleware(t *testing.T) {
	withUsage := func(r *model.ChatResponse, in, out int) *model.ChatResponse {
		r.Usage = &model.ChatUsage{InputTokens: in, OutputTokens: out}
		return r
	}
	m := &recordingModel{responses: []*model.ChatResponse{
		withUsage(toolResp("t1", "noop", map[string]interface{}{}), 80, 30),
		withUsage(textResp("final"), 10, 5),
		withUsage(textResp("second reply"), 10, 5),
	}}
	tk := tool.NewToolkit()
	_ = tk.Register("noop", "noop", map[string]interface{}{"type": "object"},
		func(_ context.Context, _ map[string]interface{}) (*tool.ToolResponse, error) {
			return tool.NewToolResponse("ok"), nil
		})
	ag := NewReActAgent(
		WithReActModel(m),
		WithReActFormatter(&mockFormatter{}),
		WithReActToolkit(tk),
		WithReActMiddleware(NewTokenBudgetMiddleware(100)),
	)

	if _, err := ag.Reply(context.Background(), message.NewMsg("user", "go", "user")); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if m.opts[0].ToolChoice != "auto" {
		t.Fatalf("first call should be unrestricted, got %q", m.opts[0].ToolChoice)
	}
	if m.opts[1].ToolChoice != "none" || !strings.Contains(lastMsgText(m.messages[1]), "token budget") {
		t.Fatalf("budget not enforced on second call: %+v", m.opts[1])
	}

	if _, err := ag.Reply(context.Background(), message.NewMsg("user", "again", "user")); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if m.opts[2].ToolChoice != "auto" {
		t.Fatalf("budget should reset for a new reply, got %q", m.opts[2].ToolChoice)
	}
}

func TestModelRouterAndFallback(t *testing.T) {
	primary := &recordingModel{name: "primary", err: errors.New("down")}
	backup := &recordingModel{name: "backup", responses: []*model.ChatResponse{textResp("from backup")}}
	cheap := &recordingModel{name: "cheap", responses: []*model.ChatResponse{textResp("from cheap")}}

	ag := NewReActAgent(
		WithReActModel(primary),
		WithReActFormatter(&mockFormatter{}),
		WithReActMiddleware(NewModelFallbackMiddleware(ModelRoute{Model: backup})),
	)
	resp, err := ag.Reply(context.Background(), message.NewMsg("user", "hi", "user"))
	if err != nil || resp.GetTextContent() != "from backup" {
		t.Fatalf("fallback failed: %v %v", resp, err)
	}

	router := NewModelRouterMiddleware(func(_ context.Context, req *ModelRequest) (*ModelRoute, error) {
		last := req.Messages[len(req.Messages)-1]
		if len(last.GetTextContent()) < 10 {
			return &ModelRoute{Model: cheap}, nil
		}
		return nil, nil
	})
	ag2 := NewReActAgent(WithReActModel(primary), WithReActFormatter(&mockFormatter{}), WithReActMiddleware(router))
	resp, err = ag2.Reply(context.Background(), message.NewMsg("user", "short", "user"))
	if err != nil || resp.GetTextContent() != "from cheap" {
		t.Fatalf("router failed: %v %v", resp, err)
	}
}

func TestMiddleware_AppliesToStream(t *testing.T) {
	m := &recordingModel{responses: []*model.ChatResponse{textResp("streamed")}}
	var seen int
	ag := NewReActAgent(
		WithReActModel(m),
		WithReActFormatter(&mockFormatter{}),
		WithReActMiddleware(Middleware{
			Model: func(ctx context.Context, req *ModelRequest, next ModelHandler) (*model.ChatResponse, error) {
				seen++
				return next(ctx, req)
			},
		}),
	)
	ch, err := ag.ReplyStream(context.Background(), message.NewMsg("user", "hi", "user"))
	if err != nil {
		t.Fatalf("ReplyStream: %v", err)
	}
	var last *message.Msg
	for msg := range ch {
		last = msg
	}
	if last == nil || last.GetTextContent() != "streamed" || seen != 1 {
		t.Fatalf("unexpected stream result: %v seen=%d", last, seen)
	}
}

func TestDeepAgent_ToolMiddleware(t *testing.T) {
	m := &recordingModel{responses: []*model.ChatResponse{
		toolResp("t1", "noop", map[string]interface{}{}),
		textResp("done"),
	}}
	tk := tool.NewToolkit()
	_ = tk.Register("noop", "noop", map[string]interface{}{"type": "object"},
		func(_ context.Context, _ map[string]interface{}) (*tool.ToolResponse, error) {
			return tool.NewToolResponse("ok"), nil
		})
	var tools []string
	ag := NewDeepAgent(
		WithDeepModel(m),
		WithDeepFormatter(&mockFormatter{}),
		WithDeepToolkit(tk),
		WithDeepOffloadDir(t.TempDir()),
		WithDeepMiddleware(Middleware{
			Tool: func(ctx context.Context, req *ToolRequest, next ToolHandler) (*tool.ToolResponse, error) {
				tools = append(tools, req.Name)
				return next(ctx, req)
			},
		}),
	)
	if _, err := ag.Reply(context.Background(), message.NewMsg("user", "go", "user")); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if len(tools) != 1 || tools[0] != "noop" {
		t.Fatalf("tool middleware not applied: %v", tools)
	}
}
