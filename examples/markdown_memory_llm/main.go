// This example wires MarkdownTieredMemory with LLMFactCompressor for LLM-based
// long-term fact extraction. Requires OPENAI_API_KEY (or compatible API).
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/vearne/agentscope-go/pkg/agent"
	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/memory"
	"github.com/vearne/agentscope-go/pkg/message"
	"github.com/vearne/agentscope-go/pkg/model"
)

func main() {
	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		log.Fatal("OPENAI_API_KEY is required for this example")
	}
	modelName := os.Getenv("OPENAI_MODEL")
	if modelName == "" {
		modelName = "gpt-4o-mini"
	}
	baseURL := os.Getenv("OPENAI_BASE_URL")

	ctx := context.Background()
	storeDir := filepath.Join(os.TempDir(), "agentscope-markdown-memory-llm-demo")
	if err := os.RemoveAll(storeDir); err != nil {
		log.Fatal(err)
	}

	chatModel := model.NewOpenAIChatModel(modelName, apiKey, baseURL, false)
	chatFmt := formatter.NewOpenAIChatFormatter()
	llmCompressor := memory.NewLLMFactCompressor(
		chatModel,
		chatFmt,
		memory.WithLLMFactMaxFacts(5),
	)

	mem, err := memory.NewMarkdownTieredMemory(
		memory.WithMarkdownBasePath(storeDir),
		memory.WithShortTermDays(3),
		memory.WithMaxSummaryFactsPerDay(5),
		memory.WithCompressor(llmCompressor),
		memory.WithAsyncLongTermCompaction(false),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Seed an expired short-term day so the next Add triggers LLM promotion.
	loc := time.Local
	oldDate := time.Now().In(loc).AddDate(0, 0, -10).Format("2006-01-02")
	seedMsgs := []*message.Msg{
		message.NewMsg("user", "My name is Alex and I work on distributed systems.", "user"),
		message.NewMsg("assistant", "Nice to meet you, Alex.", "assistant"),
		message.NewMsg("user", "Please remember I want docs written in Markdown.", "user"),
	}
	section, err := memory.EncodeMsgSection(seedMsgs[0], nil, memory.TierShortTerm, memory.KindMessage, "", nil)
	if err != nil {
		log.Fatal(err)
	}
	for _, msg := range seedMsgs[1:] {
		sec, encErr := memory.EncodeMsgSection(msg, nil, memory.TierShortTerm, memory.KindMessage, "", nil)
		if encErr != nil {
			log.Fatal(encErr)
		}
		section = section + "\n\n<!-- agentscope-msg -->\n\n" + sec
	}
	shortDir := filepath.Join(storeDir, "short-term")
	if err := os.MkdirAll(shortDir, 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shortDir, oldDate+".md"), []byte(section), 0o644); err != nil {
		log.Fatal(err)
	}

	fmt.Println("=== Promoting expired day with LLMFactCompressor ===")
	if err := mem.Add(ctx, message.NewMsg("user", "Trigger promotion with a new message.", "user")); err != nil {
		log.Fatal(err)
	}

	longDir := filepath.Join(storeDir, "long-term")
	entries, _ := os.ReadDir(longDir)
	fmt.Printf("Long-term files: %d\n", len(entries))
	for _, e := range entries {
		fmt.Printf("  - %s\n", e.Name())
	}

	fmt.Println("\n=== Summary facts in memory ===")
	for _, msg := range mem.GetMessages() {
		if msg.Metadata["kind"] != memory.KindSummary {
			continue
		}
		fmt.Printf("- %s\n", msg.GetTextContent())
	}

	// Optional: use the same store with a ReAct agent.
	a := agent.NewReActAgent(
		agent.WithReActName("memory-bot"),
		agent.WithReActModel(chatModel),
		agent.WithReActFormatter(chatFmt),
		agent.WithReActMemory(mem),
		agent.WithReActMaxIters(1),
		agent.WithReActSystemPrompt("You are a helpful assistant. Be brief."),
	)
	resp, err := a.Reply(ctx, agent.NewUserMsg("user", "What do you know about my preferences?"))
	if err != nil {
		log.Printf("agent reply (may fail without network): %v", err)
	} else {
		fmt.Printf("\n=== Agent reply ===\n%s\n", resp.GetTextContent())
	}

	fmt.Println("\nStore path:", storeDir)
}
