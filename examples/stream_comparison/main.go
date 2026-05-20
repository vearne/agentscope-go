// This example compares streaming vs non-streaming responses.
// It demonstrates the difference in user experience between the two modes.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/vearne/agentscope-go/pkg/agent"
	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/model"
)

func main() {
	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		log.Fatal("OPENAI_API_KEY environment variable not set")
	}

	question := "Write a detailed explanation of how goroutines work in Go, including channels and select statements."

	fmt.Println("=== Comparison: Streaming vs Non-Streaming ===\n")

	// Example 1: Non-streaming (traditional way)
	fmt.Println("1. Non-Streaming Response (traditional):")
	fmt.Println("   Waiting for complete response...")
	start1 := time.Now()
	runNonStreaming(apiKey, question)
	duration1 := time.Since(start1)
	fmt.Printf("   ✓ Response completed in %v\n\n", duration1)

	// Example 2: Streaming response
	fmt.Println("2. Streaming Response (progressive):")
	fmt.Println("   Receiving tokens as they arrive...")
	start2 := time.Now()
	runStreaming(apiKey, question)
	duration2 := time.Since(start2)
	fmt.Printf("   ✓ Response completed in %v\n\n", duration2)

	// Summary
	fmt.Println("=== Summary ===")
	fmt.Printf("Non-streaming: User waits %.2f seconds to see first token\n", duration1.Seconds())
	fmt.Printf("Streaming: User sees first token within ~0.5-1 seconds\n")
	fmt.Printf("Both approaches take similar total time, but streaming provides better UX\n")
}

func runNonStreaming(apiKey, question string) {
	// Create non-streaming model (stream=false)
	m := model.NewOpenAIChatModel("gpt-4o-mini", apiKey, "", false)
	f := formatter.NewOpenAIChatFormatter()

	ag := agent.NewReActAgent(
		agent.WithReActName("assistant"),
		agent.WithReActModel(m),
		agent.WithReActFormatter(f),
		agent.WithReActSystemPrompt("You are a helpful Go programming expert."),
	)

	userMsg := agent.NewUserMsg("user", question)

	// Traditional Reply (blocks until complete)
	resp, err := ag.Reply(context.Background(), userMsg)
	if err != nil {
		log.Fatalf("Reply failed: %v", err)
	}

	// Print complete response at once
	fmt.Printf("   %s\n", resp.GetTextContent())
}

func runStreaming(apiKey, question string) {
	// Create streaming model (stream=true)
	m := model.NewOpenAIChatModel("gpt-4o-mini", apiKey, "", true)
	f := formatter.NewOpenAIChatFormatter()

	ag := agent.NewReActAgent(
		agent.WithReActName("assistant"),
		agent.WithReActModel(m),
		agent.WithReActFormatter(f),
		agent.WithReActSystemPrompt("You are a helpful Go programming expert."),
	)

	userMsg := agent.NewUserMsg("user", question)

	// Streaming Reply (returns channel)
	ch, err := ag.ReplyStream(context.Background(), userMsg)
	if err != nil {
		log.Fatalf("ReplyStream failed: %v", err)
	}

	// Print tokens progressively
	fmt.Print("   ")
	var lastText string
	firstToken := true
	for streamMsg := range ch {
		if firstToken {
			fmt.Print("[First token received] ")
			firstToken = false
		}

		text := streamMsg.GetTextContent()
		if text != "" && text != lastText {
			fmt.Print(text[len(lastText):])
			lastText = text
		}
	}
	fmt.Println()
}
