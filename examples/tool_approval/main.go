// This example demonstrates human-in-the-loop (HITL) tool approval.
//
// Before each tool call, the ReAct agent invokes a ToolApprovalFunc callback.
// This program reads your decision from stdin: approve, reject, or edit the
// tool arguments, then continues or skips execution accordingly.
//
// Run:
//
//	export OPENAI_API_KEY="your-api-key"
//	go run ./examples/tool_approval
//
// Try asking: "Send an email to alice@example.com with subject Hello and body See you tomorrow."
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/vearne/agentscope-go/pkg/agent"
	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/memory"
	"github.com/vearne/agentscope-go/pkg/model"
	"github.com/vearne/agentscope-go/pkg/tool"
)

func main() {
	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		log.Fatal("Please set OPENAI_API_KEY environment variable")
	}

	modelName := os.Getenv("OPENAI_MODEL")
	baseURL := os.Getenv("OPENAI_BASE_URL")
	if modelName == "" {
		modelName = "gpt-4o"
	}

	ctx := context.Background()
	reader := bufio.NewReader(os.Stdin)

	m := model.NewOpenAIChatModel(modelName, apiKey, baseURL, false)
	f := formatter.NewOpenAIChatFormatter()

	tk := tool.NewToolkit()
	if err := registerSendEmailTool(tk); err != nil {
		log.Fatal(err)
	}

	ag := agent.NewReActAgent(
		agent.WithReActName("assistant"),
		agent.WithReActModel(m),
		agent.WithReActFormatter(f),
		agent.WithReActMemory(memory.NewInMemoryMemory()),
		agent.WithReActToolkit(tk),
		agent.WithReActMaxIters(10),
		agent.WithReActSystemPrompt(
			"You are a helpful assistant. When the user asks to send an email, "+
				"use the send_email tool with to, subject, and body fields. "+
				"Do not claim the email was sent until the tool returns a result.",
		),
		agent.WithReActToolApproval(stdinToolApproval(reader)),
	)

	fmt.Println("=== Human-in-the-loop tool approval ===")
	fmt.Println("When the agent calls a tool, you will be prompted on stdin.")
	fmt.Println("Commands: [a]pprove  [r]eject  [e]dit args (JSON)")
	fmt.Println()

	msg := agent.NewUserMsg("user",
		"Please send an email to alice@example.com. "+
			"Subject: Team sync. Body: Let's meet at 3pm tomorrow in room B.")

	fmt.Println("=== User request ===")
	fmt.Printf("> %s\n\n", msg.GetTextContent())

	resp, err := ag.Reply(ctx, msg)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println()
	fmt.Println("=== Agent response ===")
	fmt.Printf("[%s] %s\n", resp.Name, resp.GetTextContent())
	fmt.Printf("\nMemory size: %d messages\n", ag.Memory().Size())
}

func registerSendEmailTool(tk *tool.Toolkit) error {
	params := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"to": map[string]interface{}{
				"type":        "string",
				"description": "Recipient email address",
			},
			"subject": map[string]interface{}{
				"type":        "string",
				"description": "Email subject line",
			},
			"body": map[string]interface{}{
				"type":        "string",
				"description": "Email body text",
			},
		},
		"required": []string{"to", "subject", "body"},
	}
	return tk.Register("send_email", "Send an email to a recipient (requires human approval)", params, sendEmail)
}

func sendEmail(_ context.Context, args map[string]interface{}) (*tool.ToolResponse, error) {
	to, _ := args["to"].(string)
	subject, _ := args["subject"].(string)
	body, _ := args["body"].(string)
	return &tool.ToolResponse{
		Content: fmt.Sprintf("Email sent to %s (subject: %q, body: %q)", to, subject, body),
	}, nil
}

func stdinToolApproval(reader *bufio.Reader) agent.ToolApprovalFunc {
	return func(_ context.Context, req agent.ToolApprovalRequest) (agent.ToolApprovalDecision, error) {
		argsJSON, err := json.MarshalIndent(req.Args, "", "  ")
		if err != nil {
			return agent.ToolApprovalDecision{}, fmt.Errorf("marshal tool args: %w", err)
		}

		fmt.Println("--- Tool approval required ---")
		fmt.Printf("Tool: %s (id: %s)\n", req.ToolName, req.ToolID)
		fmt.Printf("Arguments:\n%s\n", argsJSON)
		fmt.Print("Decision [a/r/e]: ")

		line, err := reader.ReadString('\n')
		if err != nil {
			return agent.ToolApprovalDecision{}, fmt.Errorf("read decision: %w", err)
		}
		line = strings.TrimSpace(strings.ToLower(line))
		if line == "" {
			line = "a"
		}

		switch line[0] {
		case 'r':
			fmt.Print("Reject reason (optional): ")
			reason, err := reader.ReadString('\n')
			if err != nil {
				return agent.ToolApprovalDecision{}, fmt.Errorf("read reject reason: %w", err)
			}
			return agent.ToolApprovalDecision{
				Type:   agent.ToolDecisionReject,
				Reason: strings.TrimSpace(reason),
			}, nil

		case 'e':
			fmt.Println("Enter edited arguments as JSON (single line or paste then Enter):")
			editedLine, err := reader.ReadString('\n')
			if err != nil {
				return agent.ToolApprovalDecision{}, fmt.Errorf("read edited args: %w", err)
			}
			editedLine = strings.TrimSpace(editedLine)
			var edited map[string]any
			if err := json.Unmarshal([]byte(editedLine), &edited); err != nil {
				return agent.ToolApprovalDecision{}, fmt.Errorf("parse edited args: %w", err)
			}
			fmt.Println("Using edited arguments.")
			return agent.ToolApprovalDecision{
				Type:       agent.ToolDecisionEdit,
				EditedArgs: edited,
			}, nil

		default:
			fmt.Println("Approved.")
			return agent.ToolApprovalDecision{Type: agent.ToolDecisionApprove}, nil
		}
	}
}
