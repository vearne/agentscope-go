// This example demonstrates streaming responses from ReActAgent and DeepAgent.
// Tokens are printed progressively as they arrive from the model.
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
)

func main() {
	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		log.Fatal("OPENAI_API_KEY environment variable not set")
	}

	// Example 1: ReActAgent with streaming
	fmt.Println("=== ReActAgent Streaming Example ===")
	runReActAgentStream(apiKey)

	fmt.Println("\n" + "=== DeepAgent Streaming Example ===")
	runDeepAgentStream(apiKey)
}

func runReActAgentStream(apiKey string) {
	// Create a streaming model (stream=true)
	m := model.NewOpenAIChatModel("gpt-4o-mini", apiKey, "", true)
	f := formatter.NewOpenAIChatFormatter()

	ag := agent.NewReActAgent(
		agent.WithReActName("assistant"),
		agent.WithReActModel(m),
		agent.WithReActFormatter(f),
		agent.WithReActSystemPrompt("You are a helpful assistant."),
	)

	userMsg := agent.NewUserMsg("user", "Write a short poem about Go programming.")

	// Use ReplyStream instead of Reply
	ch, err := ag.ReplyStream(context.Background(), userMsg)
	if err != nil {
		log.Fatalf("ReplyStream failed: %v", err)
	}

	// Print tokens as they arrive
	var lastText string
	for streamMsg := range ch {
		text := streamMsg.GetTextContent()
		if text != "" && text != lastText {
			// Print only the new delta
			fmt.Print(text[len(lastText):])
			lastText = text
		}
	}
	fmt.Println()

	if lastText == "" {
		fmt.Println("(no content received)")
	}
}

func runDeepAgentStream(apiKey string) {
	// Create a streaming model
	m := model.NewOpenAIChatModel("gpt-4o-mini", apiKey, "", true)
	f := formatter.NewOpenAIChatFormatter()

	ag := agent.NewDeepAgent(
		agent.WithDeepName("deep_assistant"),
		agent.WithDeepModel(m),
		agent.WithDeepFormatter(f),
		agent.WithDeepSystemPrompt("You are a thoughtful assistant with deep reasoning capabilities."),
	)

	userMsg := message.NewMsg("user", "Explain the benefits of concurrency in Go.", "user")

	// Use ReplyStream for streaming output
	ch, err := ag.ReplyStream(context.Background(), userMsg)
	if err != nil {
		log.Fatalf("ReplyStream failed: %v", err)
	}

	// Print tokens progressively
	var lastText string
	for streamMsg := range ch {
		text := streamMsg.GetTextContent()
		if text != "" && text != lastText {
			fmt.Print(text[len(lastText):])
			lastText = text
		}
	}
	fmt.Println()

	if lastText == "" {
		fmt.Println("(no content received)")
	}
}
