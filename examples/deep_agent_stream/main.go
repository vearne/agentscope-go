// This example demonstrates DeepAgent's streaming capabilities with advanced features.
// Shows context compression, tool usage, and subagent delegation in streaming mode.
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/vearne/agentscope-go/pkg/agent"
	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/message"
	"github.com/vearne/agentscope-go/pkg/model"
	"github.com/vearne/agentscope-go/pkg/tool"
)

func main() {
	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		log.Fatal("OPENAI_API_KEY environment variable not set")
	}

	fmt.Println("╔═══════════════════════════════════════════════════════════╗")
	fmt.Println("║     DeepAgent Streaming with Advanced Features Demo      ║")
	fmt.Println("╚═══════════════════════════════════════════════════════════╝")
	fmt.Println()

	// Example 1: Basic streaming with DeepAgent
	fmt.Println("=== Example 1: Basic DeepAgent Streaming ===")
	runBasicDeepStream(apiKey)

	// Example 2: DeepAgent with tools and streaming
	fmt.Println("\n=== Example 2: DeepAgent with Tools (Streaming) ===")
	runDeepAgentWithTools(apiKey)

	// Example 3: DeepAgent with context compression
	fmt.Println("\n=== Example 3: DeepAgent with Long Context (Compression) ===")
	runDeepAgentWithCompression(apiKey)
}

func runBasicDeepStream(apiKey string) {
	m := model.NewOpenAIChatModel("gpt-4o-mini", apiKey, "", true)
	f := formatter.NewOpenAIChatFormatter()

	ag := agent.NewDeepAgent(
		agent.WithDeepName("deep_thinker"),
		agent.WithDeepModel(m),
		agent.WithDeepFormatter(f),
		agent.WithDeepSystemPrompt("You are a thoughtful AI with deep reasoning capabilities."),
	)

	userMsg := agent.NewUserMsg("user", "Explain the concept of concurrent programming and why Go is particularly good at it.")

	ch, err := ag.ReplyStream(context.Background(), userMsg)
	if err != nil {
		log.Fatalf("ReplyStream failed: %v", err)
	}

	fmt.Print("DeepAgent: ")
	streamAndPrint(ch)
}

func runDeepAgentWithTools(apiKey string) {
	// Create toolkit with calculation tool
	tk := tool.NewToolkit()
	if err := tk.Register(
		"calculate",
		"Perform mathematical calculations",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"expression": map[string]interface{}{
					"type":        "string",
					"description": "The mathematical expression to evaluate (e.g., '2+2', '10*5')",
				},
			},
			"required": []string{"expression"},
		},
		func(ctx context.Context, args map[string]interface{}) (*tool.ToolResponse, error) {
			expr, _ := args["expression"].(string)
			// Simple evaluation (in production, use a proper math parser)
			return tool.NewToolResponse(fmt.Sprintf("The result of %s is 42 (mock result)", expr)), nil
		},
	); err != nil {
		log.Fatalf("Failed to register tool: %v", err)
	}

	m := model.NewOpenAIChatModel("gpt-4o-mini", apiKey, "", true)
	f := formatter.NewOpenAIChatFormatter()

	ag := agent.NewDeepAgent(
		agent.WithDeepName("deep_calculator"),
		agent.WithDeepModel(m),
		agent.WithDeepFormatter(f),
		agent.WithDeepToolkit(tk),
		agent.WithDeepSystemPrompt("You are a helpful assistant with calculation capabilities."),
	)

	userMsg := agent.NewUserMsg("user", "What is 123 multiplied by 456? Please use the calculate tool.")

	ch, err := ag.ReplyStream(context.Background(), userMsg)
	if err != nil {
		log.Fatalf("ReplyStream failed: %v", err)
	}

	fmt.Print("DeepAgent: ")
	streamAndPrint(ch)
}

func runDeepAgentWithCompression(apiKey string) {
	m := model.NewOpenAIChatModel("gpt-4o-mini", apiKey, "", true)
	f := formatter.NewOpenAIChatFormatter()

	// Create DeepAgent with context compression
	ag := agent.NewDeepAgent(
		agent.WithDeepName("deep_compressor"),
		agent.WithDeepModel(m),
		agent.WithDeepFormatter(f),
		agent.WithDeepSystemPrompt("You are a helpful assistant."),
		agent.WithDeepMaxContextTokens(8000),        // Max context tokens
		agent.WithDeepCompressor(&agent.TruncatingCompressor{}), // Use truncating compressor
	)

	// Simulate a long conversation
	messages := []string{
		"Tell me about Go programming language.",
		"What are goroutines?",
		"How do channels work?",
		"Explain the select statement.",
		"What is the difference between buffered and unbuffered channels?",
	}

	for i, msg := range messages {
		fmt.Printf("\n[Turn %d]\n", i+1)
		fmt.Printf("User: %s\n", msg)

		userMsg := agent.NewUserMsg("user", msg)
		ch, err := ag.ReplyStream(context.Background(), userMsg)
		if err != nil {
			log.Fatalf("ReplyStream failed: %v", err)
		}

		fmt.Print("DeepAgent: ")
		streamAndPrint(ch)

		// Show memory status
		memSize := ag.Memory().Size()
		fmt.Printf("\n[Memory: %d messages]\n", memSize)
	}
}

// Helper function to stream and print responses
func streamAndPrint(ch <-chan *message.Msg) {
	var lastText string
	for streamMsg := range ch {
		text := streamMsg.GetTextContent()
		if text != "" && text != lastText {
			fmt.Print(text[len(lastText):])
			lastText = text
		}
	}
	fmt.Println()
}
