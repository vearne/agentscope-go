// This example demonstrates streaming responses with tool usage.
// The agent calls tools to get information and streams the final response.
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
	"github.com/vearne/agentscope-go/pkg/tool"
)

func main() {
	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		log.Fatal("OPENAI_API_KEY environment variable not set")
	}

	// Create toolkit with weather and time tools
	tk := tool.NewToolkit()

	// Register weather tool
	if err := tk.Register(
		"get_weather",
		"Get the current weather for a city",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"city": map[string]interface{}{
					"type":        "string",
					"description": "The city name",
				},
			},
			"required": []string{"city"},
		},
		func(ctx context.Context, args map[string]interface{}) (*tool.ToolResponse, error) {
			city, _ := args["city"].(string)
			// Simulate API call
			time.Sleep(500 * time.Millisecond)
			return tool.NewToolResponse(fmt.Sprintf("Weather in %s: Sunny, 25°C, humidity 60%%", city)), nil
		},
	); err != nil {
		log.Fatalf("Failed to register weather tool: %v", err)
	}

	// Register time tool
	if err := tk.Register(
		"get_current_time",
		"Get the current time in a specific timezone",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"timezone": map[string]interface{}{
					"type":        "string",
					"description": "The timezone (e.g., America/New_York, Asia/Shanghai)",
				},
			},
			"required": []string{"timezone"},
		},
		func(ctx context.Context, args map[string]interface{}) (*tool.ToolResponse, error) {
			timezone, _ := args["timezone"].(string)
			loc, err := time.LoadLocation(timezone)
			if err != nil {
				return tool.NewErrorResponse(fmt.Sprintf("Invalid timezone: %s", timezone)), nil
			}
			currentTime := time.Now().In(loc).Format("2006-01-02 15:04:05 MST")
			return tool.NewToolResponse(fmt.Sprintf("Current time in %s: %s", timezone, currentTime)), nil
		},
	); err != nil {
		log.Fatalf("Failed to register time tool: %v", err)
	}

	// Create streaming model
	m := model.NewOpenAIChatModel("gpt-4o-mini", apiKey, "", true)
	f := formatter.NewOpenAIChatFormatter()

	// Create ReActAgent with tools
	ag := agent.NewReActAgent(
		agent.WithReActName("assistant"),
		agent.WithReActModel(m),
		agent.WithReActFormatter(f),
		agent.WithReActToolkit(tk),
		agent.WithReActSystemPrompt("You are a helpful assistant with access to weather and time information tools."),
	)

	// Example 1: Weather query
	fmt.Println("=== Example 1: Weather Query with Streaming ===")
	runWeatherQuery(ag)

	fmt.Println("\n=== Example 2: Time Query with Streaming ===")
	runTimeQuery(ag)

	fmt.Println("\n=== Example 3: Multiple Tool Calls ===")
	runMultipleToolCalls(ag)
}

func runWeatherQuery(ag *agent.ReActAgent) {
	userMsg := agent.NewUserMsg("user", "What's the weather like in Beijing?")

	ch, err := ag.ReplyStream(context.Background(), userMsg)
	if err != nil {
		log.Fatalf("ReplyStream failed: %v", err)
	}

	fmt.Print("Assistant: ")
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

func runTimeQuery(ag *agent.ReActAgent) {
	userMsg := agent.NewUserMsg("user", "What time is it in Tokyo right now?")

	ch, err := ag.ReplyStream(context.Background(), userMsg)
	if err != nil {
		log.Fatalf("ReplyStream failed: %v", err)
	}

	fmt.Print("Assistant: ")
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

func runMultipleToolCalls(ag *agent.ReActAgent) {
	userMsg := agent.NewUserMsg("user", "What's the weather in Shanghai and what time is it there?")

	ch, err := ag.ReplyStream(context.Background(), userMsg)
	if err != nil {
		log.Fatalf("ReplyStream failed: %v", err)
	}

	fmt.Print("Assistant: ")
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
