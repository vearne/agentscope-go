// This example combines built-in and custom middlewares on a ReAct agent:
//
//   - model routing: short questions go to a cheaper model
//
//   - model fallback: retry with another provider when the primary fails
//
//   - token budget: force a wrap-up once a reply spends too many tokens
//
//   - a custom tool middleware that logs every tool call and its latency
//
//     export DEEPSEEK_API_KEY=... MOONSHOT_API_KEY=...
//     go run ./examples/middleware
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"
	"unicode/utf8"

	"github.com/vearne/agentscope-go/pkg/agent"
	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/model"
	"github.com/vearne/agentscope-go/pkg/tool"
)

func main() {
	f := formatter.NewOpenAIChatFormatter()
	strong := model.NewDeepSeekChatModel("deepseek-reasoner", os.Getenv("DEEPSEEK_API_KEY"), false)
	cheap := model.NewDeepSeekChatModel("deepseek-chat", os.Getenv("DEEPSEEK_API_KEY"), false)
	backup := model.NewMoonshotChatModel("kimi-k2-0905-preview", os.Getenv("MOONSHOT_API_KEY"), false)

	router := agent.NewModelRouterMiddleware(func(_ context.Context, req *agent.ModelRequest) (*agent.ModelRoute, error) {
		last := req.Messages[len(req.Messages)-1]
		if req.Iteration == 0 && utf8.RuneCountInString(last.GetTextContent()) < 30 {
			return &agent.ModelRoute{Model: cheap}, nil
		}
		return nil, nil
	})

	toolLogger := agent.Middleware{
		Name: "tool_logger",
		Tool: func(ctx context.Context, req *agent.ToolRequest, next agent.ToolHandler) (*tool.ToolResponse, error) {
			start := time.Now()
			resp, err := next(ctx, req)
			log.Printf("tool %s(%v) took %s, err=%v", req.Name, req.Args, time.Since(start), err)
			return resp, err
		},
	}

	tk := tool.NewToolkit()
	if err := tool.RegisterShellTool(tk); err != nil {
		log.Fatal(err)
	}

	a := agent.NewReActAgent(
		agent.WithReActName("assistant"),
		agent.WithReActModel(strong),
		agent.WithReActFormatter(f),
		agent.WithReActToolkit(tk),
		agent.WithReActMiddleware(
			agent.NewTokenBudgetMiddleware(20000),
			agent.NewModelFallbackMiddleware(agent.ModelRoute{Model: backup}),
			router,
			toolLogger,
		),
	)

	for _, q := range []string{"Hi!", "Use the shell to count the Go files under pkg/ and explain the project layout."} {
		resp, err := a.Reply(context.Background(), agent.NewUserMsg("user", q))
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("Q: %s\nA: %s\n\n", q, resp.GetTextContent())
	}
}
