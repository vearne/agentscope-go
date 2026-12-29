package agent

import (
	"context"

	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/message"
	"github.com/vearne/agentscope-go/pkg/model"
	"github.com/vearne/agentscope-go/pkg/tool"
)

// ReplyHandler produces the agent reply for an input message.
type ReplyHandler func(ctx context.Context, msg *message.Msg) (*message.Msg, error)

// ReplyMiddleware wraps a whole Reply call. It may rewrite the input, short-circuit
// by not calling next, or post-process the response.
type ReplyMiddleware func(ctx context.Context, ag AgentBase, msg *message.Msg, next ReplyHandler) (*message.Msg, error)

// ModelRequest is the input of a single model call inside the reasoning loop.
// Middleware may replace any field; Messages are formatted by Formatter right
// before Model is invoked, so swapping Model usually requires swapping Formatter.
type ModelRequest struct {
	Agent     AgentBase
	Messages  []*message.Msg
	Model     model.ChatModelBase
	Formatter formatter.FormatterBase
	Options   model.CallOption
	// ReplyID identifies the Reply/ReplyStream invocation this call belongs to.
	ReplyID string
	// Iteration is the zero-based index of the reasoning step within the reply.
	Iteration int
}

// ModelHandler performs a model call.
type ModelHandler func(ctx context.Context, req *ModelRequest) (*model.ChatResponse, error)

// ModelMiddleware wraps every model call of the reasoning loop.
type ModelMiddleware func(ctx context.Context, req *ModelRequest, next ModelHandler) (*model.ChatResponse, error)

// ToolRequest is the input of a single (already approved) tool execution.
type ToolRequest struct {
	Agent AgentBase
	Name  string
	ID    string
	Args  map[string]interface{}
}

// ToolHandler executes a tool.
type ToolHandler func(ctx context.Context, req *ToolRequest) (*tool.ToolResponse, error)

// ToolMiddleware wraps every tool execution of the reasoning loop.
type ToolMiddleware func(ctx context.Context, req *ToolRequest, next ToolHandler) (*tool.ToolResponse, error)

// Middleware bundles optional interceptors for the three extension points of an
// agent. Middlewares are applied in registration order: the first one is the
// outermost. Reply interceptors apply to Reply/ReplyStructured; Model and Tool
// interceptors apply to both Reply and ReplyStream.
type Middleware struct {
	Name  string
	Reply ReplyMiddleware
	Model ModelMiddleware
	Tool  ToolMiddleware
}

func chainReply(mws []Middleware, ag AgentBase, final ReplyHandler) ReplyHandler {
	h := final
	for i := len(mws) - 1; i >= 0; i-- {
		mw := mws[i].Reply
		if mw == nil {
			continue
		}
		next := h
		h = func(ctx context.Context, msg *message.Msg) (*message.Msg, error) {
			return mw(ctx, ag, msg, next)
		}
	}
	return h
}

func chainModel(mws []Middleware, final ModelHandler) ModelHandler {
	h := final
	for i := len(mws) - 1; i >= 0; i-- {
		mw := mws[i].Model
		if mw == nil {
			continue
		}
		next := h
		h = func(ctx context.Context, req *ModelRequest) (*model.ChatResponse, error) {
			return mw(ctx, req, next)
		}
	}
	return h
}

func chainTool(mws []Middleware, final ToolHandler) ToolHandler {
	h := final
	for i := len(mws) - 1; i >= 0; i-- {
		mw := mws[i].Tool
		if mw == nil {
			continue
		}
		next := h
		h = func(ctx context.Context, req *ToolRequest) (*tool.ToolResponse, error) {
			return mw(ctx, req, next)
		}
	}
	return h
}
