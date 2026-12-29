package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/message"
	"github.com/vearne/agentscope-go/pkg/model"
)

const budgetHint = "<system-reminder>You have reached the maximum token budget for this reply. " +
	"You MUST wrap up immediately and provide a final concluding response without invoking any tools.</system-reminder>"

const budgetStructuredHint = "<system-reminder>You have reached the maximum token budget for this reply. " +
	"You MUST wrap up immediately by calling the `" + StructuredOutputToolName +
	"` tool with the final structured output, without invoking any other tools.</system-reminder>"

// NewTokenBudgetMiddleware caps the tokens (input + output, as reported by the
// model) spent within a single reply. Once the budget is used up, the next
// model call carries a wrap-up hint and may not call tools (except the
// structured-output tool), so the reasoning loop ends. Usage is accumulated
// only for providers that report it.
func NewTokenBudgetMiddleware(maxTokens int) Middleware {
	var (
		mu      sync.Mutex
		replyID string
		used    int
	)
	return Middleware{
		Name: "token_budget",
		Model: func(ctx context.Context, req *ModelRequest, next ModelHandler) (*model.ChatResponse, error) {
			mu.Lock()
			if req.ReplyID != replyID {
				replyID = req.ReplyID
				used = 0
			}
			exhausted := used >= maxTokens
			mu.Unlock()

			if exhausted {
				hint := budgetHint
				if hasToolSchema(req.Options.Tools, StructuredOutputToolName) {
					hint = budgetStructuredHint
					req.Options.ToolChoice = StructuredOutputToolName
				} else if len(req.Options.Tools) > 0 {
					req.Options.ToolChoice = "none"
				}
				req.Messages = append(append([]*message.Msg{}, req.Messages...), message.NewMsg("user", hint, "user"))
			}

			resp, err := next(ctx, req)
			if err == nil && resp != nil && resp.Usage != nil {
				mu.Lock()
				if req.ReplyID == replyID {
					used += resp.Usage.InputTokens + resp.Usage.OutputTokens
				}
				mu.Unlock()
			}
			return resp, err
		},
	}
}

func hasToolSchema(tools []model.ToolSchema, name string) bool {
	for _, t := range tools {
		if t.Function.Name == name {
			return true
		}
	}
	return false
}

// ModelRoute selects the model (and its matching formatter) for a call.
type ModelRoute struct {
	Model     model.ChatModelBase
	Formatter formatter.FormatterBase
}

// RouteFunc chooses a route for a model request. Returning nil keeps the
// agent's default model.
type RouteFunc func(ctx context.Context, req *ModelRequest) (*ModelRoute, error)

// NewModelRouterMiddleware picks a model per call, e.g. a cheap model for simple
// turns and a strong one for complex reasoning.
func NewModelRouterMiddleware(route RouteFunc) Middleware {
	return Middleware{
		Name: "model_router",
		Model: func(ctx context.Context, req *ModelRequest, next ModelHandler) (*model.ChatResponse, error) {
			r, err := route(ctx, req)
			if err != nil {
				return nil, fmt.Errorf("route model: %w", err)
			}
			applyRoute(req, r)
			return next(ctx, req)
		},
	}
}

// NewModelFallbackMiddleware retries a failed model call with each fallback
// route in order, returning the first success. Context cancellation is not retried.
func NewModelFallbackMiddleware(fallbacks ...ModelRoute) Middleware {
	return Middleware{
		Name: "model_fallback",
		Model: func(ctx context.Context, req *ModelRequest, next ModelHandler) (*model.ChatResponse, error) {
			resp, err := next(ctx, req)
			if err == nil {
				return resp, nil
			}
			errs := []error{err}
			for i := range fallbacks {
				if ctx.Err() != nil {
					break
				}
				applyRoute(req, &fallbacks[i])
				resp, err = next(ctx, req)
				if err == nil {
					return resp, nil
				}
				errs = append(errs, err)
			}
			return nil, errors.Join(errs...)
		},
	}
}

func applyRoute(req *ModelRequest, r *ModelRoute) {
	if r == nil {
		return
	}
	if r.Model != nil {
		req.Model = r.Model
	}
	if r.Formatter != nil {
		req.Formatter = r.Formatter
	}
}
