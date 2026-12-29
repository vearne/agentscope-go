package agent

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"github.com/vearne/agentscope-go/internal/utils"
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

// replyScope carries per-reply state through the context of a single
// Reply/ReplyStream invocation.
type replyScope struct {
	id         string
	iteration  int
	structured *structuredState
}

type replyScopeKey struct{}

func withReplyScope(ctx context.Context, so *structuredState) context.Context {
	return context.WithValue(ctx, replyScopeKey{}, &replyScope{id: utils.ShortUUID(), structured: so})
}

func replyScopeFrom(ctx context.Context) *replyScope {
	if s, ok := ctx.Value(replyScopeKey{}).(*replyScope); ok {
		return s
	}
	return &replyScope{id: utils.ShortUUID()}
}

// stepRunner executes one think-and-act iteration shared by ReActAgent and DeepAgent.
type stepRunner struct {
	agent        AgentBase
	name         string
	model        model.ChatModelBase
	fmt          formatter.FormatterBase
	mem          memory.MemoryBase
	toolkit      *tool.Toolkit
	toolApproval ToolApprovalFunc
	middlewares  []Middleware
	// transformResult post-processes successful tool results (e.g. offloading).
	transformResult func(*tool.ToolResponse)
}

func nowTimestamp() string {
	return time.Now().Format("2006-01-02 15:04:05.000")
}

// run performs one iteration:
//  1. Build the model request from memory (plus structured-output tool if any)
//  2. Run it through the model middleware chain; the terminal handler formats and
//     calls (or streams) the model
//  3. Persist the assistant message and execute requested tools
//
// When ch is non-nil the model is streamed and partial messages are sent to ch.
func (r *stepRunner) run(ctx context.Context, ch chan<- *message.Msg) (*message.Msg, error) {
	ctx, span := tracing.StartSpan(ctx, "chat "+r.model.ModelName(), tracingAttributes(
		attribute.String("gen_ai.operation.name", "chat"),
		attribute.String("gen_ai.request.model", r.model.ModelName()),
	)...)
	defer span.End()

	scope := replyScopeFrom(ctx)
	so := scope.structured

	msgs := r.mem.GetMessages()
	var opts model.CallOption
	if r.toolkit != nil {
		opts.Tools = r.toolkit.GetSchemas()
	}
	if so != nil {
		opts.Tools = append(opts.Tools, so.schema)
		if so.force {
			opts.ToolChoice = so.toolName
			msgs = append(append([]*message.Msg{}, msgs...), so.hintMsg())
		}
	}
	if len(opts.Tools) > 0 && opts.ToolChoice == "" {
		opts.ToolChoice = "auto"
	}

	req := &ModelRequest{
		Agent:     r.agent,
		Messages:  msgs,
		Model:     r.model,
		Formatter: r.fmt,
		Options:   opts,
		ReplyID:   scope.id,
		Iteration: scope.iteration,
	}
	scope.iteration++

	chatResp, err := chainModel(r.middlewares, r.modelTerminal(span, ch))(ctx, req)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	if chatResp == nil {
		chatResp = model.NewChatResponse(nil)
	}

	assistantMsg := &message.Msg{
		ID:        utils.ShortUUID(),
		Name:      r.name,
		Role:      "assistant",
		Content:   chatResp.Content,
		Timestamp: nowTimestamp(),
	}
	if err := r.mem.Add(ctx, assistantMsg); err != nil {
		return nil, fmt.Errorf("add assistant message: %w", err)
	}
	if ch == nil {
		if sc := studio.GetClient(); sc != nil {
			studio.ForwardMessage(ctx, r.name, "assistant", assistantMsg)
		}
	}

	if !chatResp.HasToolUse() {
		span.SetStatus(codes.Ok, "")
		return assistantMsg, nil
	}

	var toolResultBlocks []message.ContentBlock
	for _, block := range chatResp.GetToolUseBlocks() {
		toolName := message.GetBlockToolUseName(block)
		toolID := message.GetBlockToolUseID(block)
		toolInput := message.GetBlockToolUseInput(block)
		if so != nil && toolName == so.toolName {
			toolResultBlocks = append(toolResultBlocks, so.handle(toolID, toolInput))
			continue
		}
		toolResultBlocks = append(toolResultBlocks, r.executeTool(ctx, toolName, toolID, toolInput))
	}

	toolResultMsg := &message.Msg{
		ID:        utils.ShortUUID(),
		Name:      "tool",
		Role:      "tool",
		Content:   toolResultBlocks,
		Timestamp: nowTimestamp(),
	}
	if err := r.mem.Add(ctx, toolResultMsg); err != nil {
		return nil, fmt.Errorf("add tool result: %w", err)
	}
	if sc := studio.GetClient(); sc != nil {
		studio.ForwardMessage(ctx, "tool", "tool", toolResultMsg)
	}

	span.SetStatus(codes.Ok, "")
	return assistantMsg, nil
}

func (r *stepRunner) modelTerminal(span trace.Span, ch chan<- *message.Msg) ModelHandler {
	return func(ctx context.Context, req *ModelRequest) (*model.ChatResponse, error) {
		if name := req.Model.ModelName(); name != r.model.ModelName() {
			span.SetName("chat " + name)
			span.SetAttributes(attribute.String("gen_ai.request.model", name))
		}

		formatCtx, formatSpan := tracing.StartSpan(ctx, "format "+r.name, tracingAttributes(
			attribute.String("gen_ai.operation.name", "format"),
			attribute.String("gen_ai.agent.name", r.name),
		)...)
		formatted, err := req.Formatter.Format(req.Messages)
		if err != nil {
			formatSpan.SetAttributes(spanInputAttrsOnly(req.Messages)...)
			formatSpan.RecordError(err)
			formatSpan.SetStatus(codes.Error, err.Error())
			formatSpan.End()
			return nil, fmt.Errorf("format messages: %w", err)
		}
		formatSpan.SetAttributes(spanIOAttrs(req.Messages, formatted)...)
		formatSpan.SetStatus(codes.Ok, "")
		formatSpan.End()

		var callOpts []model.CallOption
		if !reflect.ValueOf(req.Options).IsZero() {
			callOpts = append(callOpts, req.Options)
		}

		var chatResp *model.ChatResponse
		if ch == nil {
			chatResp, err = req.Model.Call(formatCtx, formatted, callOpts...)
			if err != nil {
				span.SetAttributes(spanInputAttrsOnly(formatted)...)
				return nil, fmt.Errorf("model call: %w", err)
			}
		} else {
			chatResp, err = r.streamModel(ctx, formatCtx, req.Model, formatted, callOpts, ch)
			if err != nil {
				span.SetAttributes(spanInputAttrsOnly(formatted)...)
				return nil, err
			}
		}

		if chatResp != nil {
			attrs := spanIOAttrs(formatted, chatResp.Content)
			if chatResp.Usage != nil {
				attrs = append(attrs,
					attribute.Int("gen_ai.usage.input_tokens", chatResp.Usage.InputTokens),
					attribute.Int("gen_ai.usage.output_tokens", chatResp.Usage.OutputTokens),
				)
			}
			span.SetAttributes(attrs...)
		}
		return chatResp, nil
	}
}

func (r *stepRunner) streamModel(ctx, formatCtx context.Context, m model.ChatModelBase, formatted []model.FormattedMessage,
	callOpts []model.CallOption, ch chan<- *message.Msg) (*model.ChatResponse, error) {
	streamCh, err := m.Stream(formatCtx, formatted, callOpts...)
	if err != nil {
		return nil, fmt.Errorf("model stream: %w", err)
	}

	final := &model.ChatResponse{Type: "chat"}
	for streamResp := range streamCh {
		final.Content = streamResp.Content
		if streamResp.ID != "" {
			final.ID = streamResp.ID
		}
		if streamResp.Usage != nil {
			final.Usage = streamResp.Usage
		}

		streamMsg := &message.Msg{
			ID:        utils.ShortUUID(),
			Name:      r.name,
			Role:      "assistant",
			Content:   streamResp.Content,
			Timestamp: nowTimestamp(),
		}
		ch <- streamMsg

		if sc := studio.GetClient(); sc != nil {
			studio.ForwardMessage(ctx, r.name, "assistant", streamMsg)
		}
	}
	return final, nil
}

// executeTool runs approval, the tool middleware chain and the tool itself,
// always returning a tool_result block so the model can react to failures.
func (r *stepRunner) executeTool(ctx context.Context, toolName, toolID string, toolInput interface{}) message.ContentBlock {
	args, ok := toMap(toolInput)
	if !ok {
		return message.NewToolResultBlock(toolID, fmt.Sprintf("invalid tool input: %v", toolInput), true)
	}

	_, toolSpan := tracing.StartSpan(ctx, "execute_tool "+toolName, tracingAttributes(
		attribute.String("gen_ai.operation.name", "execute_tool"),
		attribute.String("gen_ai.tool.name", toolName),
	)...)
	defer toolSpan.End()
	toolSpan.SetAttributes(spanToolInputAttrsOnly(args)...)

	if r.toolApproval != nil {
		decision, approvalErr := r.toolApproval(ctx, ToolApprovalRequest{
			ToolName: toolName,
			ToolID:   toolID,
			Args:     args,
		})
		if approvalErr != nil {
			toolSpan.AddEvent("tool_approval_error")
			toolSpan.RecordError(approvalErr)
			toolSpan.SetStatus(codes.Error, approvalErr.Error())
			return message.NewToolResultBlock(toolID, fmt.Sprintf("tool approval error: %v", approvalErr), true)
		}
		switch decision.Type {
		case ToolDecisionReject:
			reason := decision.Reason
			if reason == "" {
				reason = "tool call rejected by human"
			}
			toolSpan.AddEvent("tool_rejected")
			toolSpan.SetAttributes(spanToolOutputAttrsOnly(map[string]any{
				"error":     reason,
				"tool_name": toolName,
			})...)
			toolSpan.SetStatus(codes.Ok, "rejected")
			return message.NewToolResultBlock(toolID, reason, true)
		case ToolDecisionEdit:
			if decision.EditedArgs != nil {
				args = decision.EditedArgs
				toolSpan.SetAttributes(spanToolInputAttrsOnly(args)...)
			}
			toolSpan.AddEvent("tool_args_edited")
		case ToolDecisionApprove:
			toolSpan.AddEvent("tool_approved")
		}
	}

	terminal := func(ctx context.Context, req *ToolRequest) (*tool.ToolResponse, error) {
		if r.toolkit == nil {
			return nil, fmt.Errorf("tool %q not found", req.Name)
		}
		return r.toolkit.Execute(ctx, req.Name, req.Args)
	}
	result, execErr := chainTool(r.middlewares, terminal)(ctx, &ToolRequest{
		Agent: r.agent,
		Name:  toolName,
		ID:    toolID,
		Args:  args,
	})
	if execErr == nil && result == nil {
		execErr = fmt.Errorf("tool %q returned no result", toolName)
	}
	if execErr != nil {
		toolSpan.SetAttributes(spanToolOutputAttrsOnly(map[string]any{
			"error": execErr.Error(),
		})...)
		toolSpan.RecordError(execErr)
		toolSpan.SetStatus(codes.Error, execErr.Error())
		return message.NewToolResultBlock(toolID, execErr.Error(), true)
	}

	if r.transformResult != nil {
		r.transformResult(result)
	}

	toolSpan.SetAttributes(spanToolOutputAttrsOnly(map[string]any{
		"content":   result.Content,
		"is_error":  result.IsError,
		"tool_name": toolName,
	})...)
	toolSpan.SetStatus(codes.Ok, "")
	return message.NewToolResultBlock(toolID, result.Content, result.IsError)
}
