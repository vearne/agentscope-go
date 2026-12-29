package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/vearne/agentscope-go/internal/utils"
	"github.com/vearne/agentscope-go/pkg/backend"
	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/memory"
	"github.com/vearne/agentscope-go/pkg/message"
	"github.com/vearne/agentscope-go/pkg/model"
	"github.com/vearne/agentscope-go/pkg/studio"
	"github.com/vearne/agentscope-go/pkg/tool"
	"github.com/vearne/agentscope-go/pkg/tracing"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const defaultMaxIters = 10

// gen_ai.*.messages OTEL attributes are strings; Studio parses JSON. Keep a
// conservative size so OTLP collectors do not drop oversized spans.
const maxGenAIMessagesAttrBytes = 32000

func truncateGenAIMessagesJSON(s string) string {
	if len(s) <= maxGenAIMessagesAttrBytes {
		return s
	}
	return s[:maxGenAIMessagesAttrBytes] + "…[truncated]"
}

func stringifyGenAITracePayload(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		fallback, _ := json.Marshal(map[string]string{"error": err.Error()})
		return truncateGenAIMessagesJSON(string(fallback))
	}
	return truncateGenAIMessagesJSON(string(b))
}

// toGenAIMessages converts various input types to GenAI message format.
// Supports []*message.Msg, []message.ContentBlock, and []model.FormattedMessage.
func toGenAIMessages(input any) []message.GenAIMessage {
	switch v := input.(type) {
	case []*message.Msg:
		return message.ConvertMsgsToGenAIMessages(v)
	case []message.ContentBlock:
		if len(v) == 0 {
			return []message.GenAIMessage{}
		}
		msg := &message.Msg{Content: v, Role: "user"}
		return []message.GenAIMessage{message.ConvertMsgToGenAIMessage(msg)}
	case []model.FormattedMessage:
		if len(v) == 0 {
			return []message.GenAIMessage{}
		}
		result := make([]message.GenAIMessage, len(v))
		for i, fm := range v {
			role, _ := fm["role"].(string)
			content, _ := fm["content"].(string)
			result[i] = message.GenAIMessage{
				Role: role,
				Parts: []message.GenAIPart{
					{"type": "text", "content": content},
				},
				FinishReason: "stop",
			}
		}
		return result
	default:
		if m, ok := input.(*message.Msg); ok {
			return []message.GenAIMessage{message.ConvertMsgToGenAIMessage(m)}
		}
		return []message.GenAIMessage{}
	}
}

// spanIOAttrs sets both OpenTelemetry GenAI keys and flat "input"/"output"
// keys. agentscope-studio's TraceDetailPage reads gen_ai.*.messages first,
// then falls back to top-level "input" / "output"; flat keys also survive
// attribute unflattening edge cases in the OTLP decoder.
func spanIOAttrs(input, output any) []attribute.KeyValue {
	inMsgs := toGenAIMessages(input)
	outMsgs := toGenAIMessages(output)
	return []attribute.KeyValue{
		attribute.String("gen_ai.input.messages", stringifyGenAITracePayload(inMsgs)),
		attribute.String("gen_ai.output.messages", stringifyGenAITracePayload(outMsgs)),
		attribute.String("input", stringifyGenAITracePayload(inMsgs)),
		attribute.String("output", stringifyGenAITracePayload(outMsgs)),
	}
}

func spanInputAttrsOnly(input any) []attribute.KeyValue {
	inMsgs := toGenAIMessages(input)
	return []attribute.KeyValue{
		attribute.String("gen_ai.input.messages", stringifyGenAITracePayload(inMsgs)),
		attribute.String("input", stringifyGenAITracePayload(inMsgs)),
	}
}

func spanOutputAttrsOnly(output any) []attribute.KeyValue {
	outMsgs := toGenAIMessages(output)
	return []attribute.KeyValue{
		attribute.String("gen_ai.output.messages", stringifyGenAITracePayload(outMsgs)),
		attribute.String("output", stringifyGenAITracePayload(outMsgs)),
	}
}

func spanToolInputAttrsOnly(args map[string]any) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.String("gen_ai.tool.call.arguments", stringifyGenAITracePayload(args)),
	}
}

func spanToolOutputAttrsOnly(result map[string]any) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.String("gen_ai.tool.call.result", stringifyGenAITracePayload(result)),
	}
}

type ReActOption func(*ReActAgent)

func WithReActName(name string) ReActOption {
	return func(a *ReActAgent) { a.name = name }
}

func WithReActModel(m model.ChatModelBase) ReActOption {
	return func(a *ReActAgent) { a.model = m }
}

func WithReActMemory(mem memory.MemoryBase) ReActOption {
	return func(a *ReActAgent) { a.mem = mem }
}

func WithReActFormatter(f formatter.FormatterBase) ReActOption {
	return func(a *ReActAgent) { a.fmt = f }
}

func WithReActToolkit(tk *tool.Toolkit) ReActOption {
	return func(a *ReActAgent) { a.toolkit = tk }
}

func WithReActMaxIters(n int) ReActOption {
	return func(a *ReActAgent) { a.maxIters = n }
}

func WithReActSystemPrompt(prompt string) ReActOption {
	return func(a *ReActAgent) { a.sysPrompt = prompt }
}

func WithReActPreReply(h HookFunc) ReActOption {
	return func(a *ReActAgent) { a.hooks.preReply = append(a.hooks.preReply, h) }
}

func WithReActPostReply(h HookFunc) ReActOption {
	return func(a *ReActAgent) { a.hooks.postReply = append(a.hooks.postReply, h) }
}

func WithReActBackend(b backend.Backend) ReActOption {
	return func(a *ReActAgent) {
		if a.toolkit == nil {
			a.toolkit = tool.NewToolkit()
		}
		a.toolkit.SetBackend(b)
		_ = tool.RegisterBackendTools(a.toolkit)
	}
}

func WithReActToolApproval(fn ToolApprovalFunc) ReActOption {
	return func(a *ReActAgent) { a.hooks.toolApproval = fn }
}

// WithReActMiddleware appends middlewares; the first registered is the outermost.
func WithReActMiddleware(mws ...Middleware) ReActOption {
	return func(a *ReActAgent) { a.middlewares = append(a.middlewares, mws...) }
}

type ReActAgent struct {
	id          string
	name        string
	sysPrompt   string
	model       model.ChatModelBase
	mem         memory.MemoryBase
	fmt         formatter.FormatterBase
	toolkit     *tool.Toolkit
	maxIters    int
	hooks       hooks
	middlewares []Middleware

	interrupted atomic.Bool
	cancelMu    sync.Mutex
	cancelFunc  context.CancelFunc
}

func NewReActAgent(opts ...ReActOption) *ReActAgent {
	a := &ReActAgent{
		id:       utils.ShortUUID(),
		name:     "react_agent",
		maxIters: defaultMaxIters,
	}
	for _, opt := range opts {
		opt(a)
	}
	if a.mem == nil {
		a.mem = memory.NewInMemoryMemory()
	}
	if sc := studio.GetClient(); sc != nil {
		a.hooks.preReply = append(a.hooks.preReply, func(ctx context.Context, ag AgentBase, msg *message.Msg, resp *message.Msg) {
			studio.ForwardMessage(ctx, msg.Name, msg.Role, msg)
		})
		a.hooks.postReply = append(a.hooks.postReply, func(ctx context.Context, ag AgentBase, msg *message.Msg, resp *message.Msg) {
			studio.ForwardMessage(ctx, ag.Name(), "assistant", resp)
		})
	}
	return a
}

func (a *ReActAgent) ID() string   { return a.id }
func (a *ReActAgent) Name() string { return a.name }

func (a *ReActAgent) Memory() memory.MemoryBase {
	return a.mem
}

func (a *ReActAgent) Reply(ctx context.Context, msg *message.Msg) (*message.Msg, error) {
	return a.reply(ctx, msg, nil)
}

// ReplyStructured runs the ReAct loop and requires the model to finish by
// calling the generate_response tool whose schema is derived from out, which
// must be a pointer to a struct. On success out is populated and the returned
// message carries the raw output under metadata["structured_output"]. If the
// reply is interrupted, the interrupt message is returned and out is untouched.
func (a *ReActAgent) ReplyStructured(ctx context.Context, msg *message.Msg, out interface{}) (*message.Msg, error) {
	so, err := newStructuredState(out)
	if err != nil {
		return nil, err
	}
	resp, err := a.reply(ctx, msg, so)
	if err != nil {
		return nil, err
	}
	if so.done {
		reflect.ValueOf(out).Elem().Set(so.value.Elem())
	}
	return resp, nil
}

func (a *ReActAgent) reply(ctx context.Context, msg *message.Msg, so *structuredState) (*message.Msg, error) {
	ctx, span := tracing.StartSpan(ctx, "invoke_agent "+a.name, tracingAttributes(
		attribute.String("gen_ai.operation.name", "invoke_agent"),
		attribute.String("gen_ai.agent.name", a.name),
	)...)
	defer span.End()

	if msg != nil {
		span.SetAttributes(spanInputAttrsOnly([]*message.Msg{msg})...)
	}

	ctx = withReplyScope(ctx, so)
	handler := chainReply(a.middlewares, a, func(ctx context.Context, msg *message.Msg) (*message.Msg, error) {
		return a.replyCore(ctx, msg, so)
	})
	resp, err := handler(ctx, msg)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}

	if resp != nil {
		span.SetAttributes(spanOutputAttrsOnly([]*message.Msg{resp})...)
	}
	span.SetStatus(codes.Ok, "")
	return resp, nil
}

func (a *ReActAgent) replyCore(ctx context.Context, msg *message.Msg, so *structuredState) (*message.Msg, error) {
	span := trace.SpanFromContext(ctx)

	for _, h := range a.hooks.preReply {
		h(ctx, a, msg, nil)
	}

	if err := a.prepareMemory(ctx, msg); err != nil {
		return nil, err
	}

	a.interrupted.Store(false)
	ctx, cancel := context.WithCancel(ctx)
	a.cancelMu.Lock()
	a.cancelFunc = cancel
	a.cancelMu.Unlock()
	defer func() {
		cancel()
		a.interrupted.Store(false)
		a.cancelMu.Lock()
		a.cancelFunc = nil
		a.cancelMu.Unlock()
	}()

	var resp *message.Msg
	var err error
	for i := 0; i < a.maxIters; i++ {
		resp, err = a.thinkAndAct(ctx)
		if a.interrupted.Load() {
			span.AddEvent("interrupted")
			return a.HandleInterrupt(ctx, msg)
		}
		if err != nil {
			return nil, err
		}

		if so != nil {
			if so.done {
				break
			}
			if !hasToolUse(resp) {
				so.force = true
			}
			continue
		}
		if !hasToolUse(resp) {
			break
		}
	}

	if so != nil {
		if !so.done {
			return nil, fmt.Errorf("structured output not generated within %d iterations", a.maxIters)
		}
		resp = so.finalMsg(a.name, resp)
		if err := a.mem.Add(ctx, resp); err != nil {
			return nil, fmt.Errorf("add structured output message: %w", err)
		}
	}

	for _, h := range a.hooks.postReply {
		h(ctx, a, msg, resp)
	}
	return resp, nil
}

// prepareMemory stores the incoming message and keeps the system prompt first.
func (a *ReActAgent) prepareMemory(ctx context.Context, msg *message.Msg) error {
	if msg != nil {
		if err := a.mem.Add(ctx, msg); err != nil {
			return fmt.Errorf("add message to memory: %w", err)
		}
	}

	if a.sysPrompt != "" {
		sysMsg := message.NewMsg("system", a.sysPrompt, "system")
		existing := a.mem.GetMessages()
		restored := append([]*message.Msg{sysMsg}, existing...)
		if err := a.mem.Clear(ctx); err != nil {
			return fmt.Errorf("clear memory: %w", err)
		}
		if err := a.mem.Add(ctx, restored...); err != nil {
			return fmt.Errorf("add messages to memory: %w", err)
		}
	}
	return nil
}

// ReplyStream returns a channel that streams response messages progressively.
// Each message sent through the channel represents an incremental update of the response.
// The channel is closed when the response is complete or an error occurs.
// Model and tool middlewares apply; reply middlewares do not.
func (a *ReActAgent) ReplyStream(ctx context.Context, msg *message.Msg) (<-chan *message.Msg, error) {
	ctx, span := tracing.StartSpan(ctx, "invoke_agent "+a.name, tracingAttributes(
		attribute.String("gen_ai.operation.name", "invoke_agent"),
		attribute.String("gen_ai.agent.name", a.name),
	)...)
	ctx = withReplyScope(ctx, nil)

	if msg != nil {
		span.SetAttributes(spanInputAttrsOnly([]*message.Msg{msg})...)
	}

	for _, h := range a.hooks.preReply {
		h(ctx, a, msg, nil)
	}

	if err := a.prepareMemory(ctx, msg); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		span.End()
		return nil, err
	}

	a.interrupted.Store(false)
	ctx, cancel := context.WithCancel(ctx)
	a.cancelMu.Lock()
	a.cancelFunc = cancel
	a.cancelMu.Unlock()

	ch := make(chan *message.Msg, 8)
	go func() {
		defer close(ch)
		defer span.End()
		defer func() {
			cancel()
			a.interrupted.Store(false)
			a.cancelMu.Lock()
			a.cancelFunc = nil
			a.cancelMu.Unlock()
		}()

		var finalResp *message.Msg
		for i := 0; i < a.maxIters; i++ {
			resp, err := a.thinkAndActStream(ctx, ch)
			if a.interrupted.Load() {
				span.AddEvent("interrupted")
				hResp, hErr := a.HandleInterrupt(ctx, msg)
				if hErr != nil {
					span.RecordError(hErr)
					span.SetStatus(codes.Error, hErr.Error())
					return
				}
				ch <- hResp
				for _, h := range a.hooks.postReply {
					h(ctx, a, msg, hResp)
				}
				span.SetStatus(codes.Ok, "")
				return
			}
			if err != nil {
				span.RecordError(err)
				span.SetStatus(codes.Error, err.Error())
				return
			}

			finalResp = resp
			if !hasToolUse(resp) {
				break
			}
		}

		for _, h := range a.hooks.postReply {
			h(ctx, a, msg, finalResp)
		}

		if finalResp != nil {
			span.SetAttributes(spanOutputAttrsOnly([]*message.Msg{finalResp})...)
		}
		span.SetStatus(codes.Ok, "")
	}()

	return ch, nil
}

func (a *ReActAgent) Observe(ctx context.Context, msg *message.Msg) error {
	if msg != nil {
		return a.mem.Add(ctx, msg)
	}
	return nil
}

func (a *ReActAgent) runner() *stepRunner {
	return &stepRunner{
		agent:        a,
		name:         a.name,
		model:        a.model,
		fmt:          a.fmt,
		mem:          a.mem,
		toolkit:      a.toolkit,
		toolApproval: a.hooks.toolApproval,
		middlewares:  a.middlewares,
	}
}

// thinkAndAct executes a single iteration of the ReAct loop: format memory,
// call the model (through model middlewares) and execute requested tools.
// The caller decides whether to iterate again based on the returned message.
func (a *ReActAgent) thinkAndAct(ctx context.Context) (*message.Msg, error) {
	return a.runner().run(ctx, nil)
}

// thinkAndActStream performs one iteration with streaming output.
// It sends incremental messages through the provided channel.
func (a *ReActAgent) thinkAndActStream(ctx context.Context, ch chan<- *message.Msg) (*message.Msg, error) {
	return a.runner().run(ctx, ch)
}

func tracingAttributes(extra ...attribute.KeyValue) []attribute.KeyValue {
	attrs := make([]attribute.KeyValue, 0, len(extra)+1)
	if sc := studio.GetClient(); sc != nil {
		attrs = append(attrs, attribute.String("gen_ai.conversation.id", sc.RunID()))
	}
	attrs = append(attrs, extra...)
	return attrs
}

func (a *ReActAgent) Interrupt() {
	a.interrupted.Store(true)
	a.cancelMu.Lock()
	if a.cancelFunc != nil {
		a.cancelFunc()
	}
	a.cancelMu.Unlock()
}

func (a *ReActAgent) HandleInterrupt(ctx context.Context, msg *message.Msg) (*message.Msg, error) {
	// Use a context that is not cancelled so that Studio forwarding and
	// post-reply hooks can complete. The caller's ctx is already cancelled
	// because Interrupt() invoked cancelFunc().
	studioCtx := context.WithoutCancel(ctx)

	resp := &message.Msg{
		ID:        utils.ShortUUID(),
		Name:      a.name,
		Role:      "assistant",
		Content:   []message.ContentBlock{message.NewTextBlock("I noticed that you have interrupted me. What can I do for you?")},
		Metadata:  map[string]interface{}{"_is_interrupted": true},
		Timestamp: time.Now().Format("2006-01-02 15:04:05.000"),
	}
	if err := a.mem.Add(studioCtx, resp); err != nil {
		return nil, fmt.Errorf("add interrupted message to memory: %w", err)
	}

	for _, h := range a.hooks.postReply {
		h(studioCtx, a, msg, resp)
	}

	if sc := studio.GetClient(); sc != nil {
		studio.ForwardMessage(studioCtx, a.name, "assistant", resp)
	}
	return resp, nil
}

func hasToolUse(msg *message.Msg) bool {
	if msg == nil {
		return false
	}
	for _, block := range msg.Content {
		if message.IsToolUseBlock(block) {
			return true
		}
	}
	return false
}

func toMap(v interface{}) (map[string]interface{}, bool) {
	switch val := v.(type) {
	case map[string]interface{}:
		return val, true
	case string:
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(val), &m); err == nil {
			return m, true
		}
		return nil, false
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, false
		}
		var m map[string]interface{}
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, false
		}
		return m, true
	}
}
