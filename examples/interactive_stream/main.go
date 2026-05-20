// This example demonstrates an interactive chat with streaming responses.
// Type your questions and see the assistant's responses stream in real-time.
package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/vearne/agentscope-go/pkg/agent"
	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/model"
)

func main() {
	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		log.Fatal("OPENAI_API_KEY environment variable not set")
	}

	// Create streaming model
	m := model.NewOpenAIChatModel("gpt-4o-mini", apiKey, "", true)
	f := formatter.NewOpenAIChatFormatter()

	// Create agent
	ag := agent.NewReActAgent(
		agent.WithReActName("assistant"),
		agent.WithReActModel(m),
		agent.WithReActFormatter(f),
		agent.WithReActSystemPrompt("You are a friendly and helpful AI assistant. Keep your responses concise but informative."),
	)

	// Welcome message
	fmt.Println("╔══════════════════════════════════════════════════════╗")
	fmt.Println("║      Interactive Streaming Chat with AI Agent       ║")
	fmt.Println("╚══════════════════════════════════════════════════════╝")
	fmt.Println()
	fmt.Println("Type your messages and see responses stream in real-time.")
	fmt.Println("Commands: 'quit' or 'exit' to quit, 'clear' to clear history")
	fmt.Println("──────────────────────────────────────────────────────")
	fmt.Println()

	// Interactive loop
	scanner := bufio.NewScanner(os.Stdin)
	messageCount := 0

	for {
		// Prompt for user input
		fmt.Print("\033[36mYou:\033[0m ")
		if !scanner.Scan() {
			break
		}

		userInput := strings.TrimSpace(scanner.Text())
		if userInput == "" {
			continue
		}

		// Handle commands
		if userInput == "quit" || userInput == "exit" {
			fmt.Println("\033[33mGoodbye! 👋\033[0m")
			break
		}

		if userInput == "clear" {
			if err := ag.Memory().Clear(context.Background()); err != nil {
				log.Printf("Failed to clear memory: %v", err)
			}
			messageCount = 0
			fmt.Println("\033[33m[History cleared]\033[0m\n")
			continue
		}

		// Create user message
		userMsg := agent.NewUserMsg("user", userInput)
		messageCount++

		// Stream response
		fmt.Print("\033[32mAssistant:\033[0m ")
		ch, err := ag.ReplyStream(context.Background(), userMsg)
		if err != nil {
			log.Printf("\033[31mError: %v\033[0m\n", err)
			continue
		}

		// Print streaming response
		var lastText string
		for streamMsg := range ch {
			text := streamMsg.GetTextContent()
			if text != "" && text != lastText {
				fmt.Print(text[len(lastText):])
				lastText = text
			}
		}
		fmt.Println()
		fmt.Println()

		messageCount++
	}

	// Show statistics
	if messageCount > 0 {
		fmt.Printf("\n\033[33mSession summary: %d messages exchanged\033[0m\n", messageCount)
	}
}
