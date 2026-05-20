// This example demonstrates MarkdownTieredMemory: short-term daily markdown files,
// promotion to long-term summary facts, and mark-based retrieval.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/vearne/agentscope-go/pkg/memory"
	"github.com/vearne/agentscope-go/pkg/message"
)

func main() {
	ctx := context.Background()
	base := filepath.Join(os.TempDir(), "agentscope-markdown-memory-demo")
	if err := os.RemoveAll(base); err != nil {
		log.Fatal(err)
	}

	loc := time.FixedZone("demo", 8*3600)
	oldDate := "2026-04-01"
	shortDir := filepath.Join(base, "short-term")
	if err := os.MkdirAll(shortDir, 0o755); err != nil {
		log.Fatal(err)
	}
	oldMsg := message.NewMsg("user", "I prefer Redis for caching in production.", "user")
	section, err := memory.EncodeMsgSection(oldMsg, []string{"infra"}, memory.TierShortTerm, memory.KindMessage, "", nil)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shortDir, oldDate+".md"), []byte(section), 0o644); err != nil {
		log.Fatal(err)
	}

	mem, err := memory.NewMarkdownTieredMemory(
		memory.WithMarkdownBasePath(base),
		memory.WithShortTermDays(7),
		memory.WithTimezone(loc),
		memory.WithMaxSummaryFactsPerDay(5),
		memory.WithAsyncLongTermCompaction(false),
		memory.WithLongTermLimit(memory.LongTermLimit{
			MaxEntries: 100,
			MaxBytes:   1 << 20,
			Threshold:  0.2,
		}),
	)
	if err != nil {
		log.Fatal(err)
	}

	todayJob := message.NewMsg("user", "Today I am designing a markdown memory module.", "user")
	todayReply := message.NewMsg("assistant", "We can store messages as YAML frontmatter sections.", "assistant")
	if err := mem.AddWithMarks(ctx, []*message.Msg{todayJob}, []string{"work"}); err != nil {
		log.Fatal(err)
	}
	if err := mem.Add(ctx, todayReply); err != nil {
		log.Fatal(err)
	}

	fmt.Println("=== Storage layout ===")
	printTree(base, "")

	fmt.Printf("\n=== All messages (short + long summaries): %d ===\n", mem.Size())
	for _, msg := range mem.GetMessages() {
		kind, _ := msg.Metadata["kind"].(string)
		tier, _ := msg.Metadata["tier"].(string)
		fmt.Printf("- [%s/%s] %s: %s\n", tier, kind, msg.Role, truncate(msg.GetTextContent(), 72))
	}

	work, err := mem.GetMemory(ctx, "work", "", false)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("\n=== Mark 'work' (today's short-term): %d ===\n", len(work))
	for _, msg := range work {
		fmt.Printf("  %s\n", msg.GetTextContent())
	}
	fmt.Println("\n(Promoted summaries are stored as kind=summary in long-term/; marks are not copied automatically.)")

	metaPath := filepath.Join(base, "meta.json")
	data, err := os.ReadFile(metaPath)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("\n=== meta.json (no compressed_summary) ===\n%s\n", truncate(string(data), 400))

	fmt.Println("\nDone. Files remain under:", base)
}

func printTree(root, indent string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		path := filepath.Join(root, e.Name())
		fmt.Println(indent + e.Name())
		if e.IsDir() {
			printTree(path, indent+"  ")
		}
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
