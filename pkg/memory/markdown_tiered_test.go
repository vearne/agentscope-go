package memory

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vearne/agentscope-go/pkg/message"
)

var _ MemoryBase = (*MarkdownTieredMemory)(nil)

func TestMarkdownTieredMemory_AddAndGet(t *testing.T) {
	dir := t.TempDir()
	mem, err := NewMarkdownTieredMemory(
		WithMarkdownBasePath(dir),
		WithShortTermDays(7),
		WithAsyncLongTermCompaction(false),
	)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	msg := message.NewMsg("user", "hello markdown memory", "user")
	if err := mem.Add(ctx, msg); err != nil {
		t.Fatal(err)
	}
	msgs := mem.GetMessages()
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if msgs[0].GetTextContent() != "hello markdown memory" {
		t.Fatalf("unexpected content: %q", msgs[0].GetTextContent())
	}
	if mem.Size() != 1 {
		t.Fatalf("expected size 1, got %d", mem.Size())
	}
}

func TestMarkdownTieredMemory_Promotion(t *testing.T) {
	dir := t.TempDir()
	loc := time.FixedZone("test", 0)
	oldDate := "2026-05-01"

	shortDir := filepath.Join(dir, "short-term")
	if err := os.MkdirAll(shortDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldMsg := message.NewMsg("user", "old day message", "user")
	section, err := encodeMsgSection(oldMsg, nil, tierShortTerm, kindMessage, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shortDir, oldDate+".md"), []byte(section), 0o644); err != nil {
		t.Fatal(err)
	}

	mem, err := NewMarkdownTieredMemory(
		WithMarkdownBasePath(dir),
		WithShortTermDays(7),
		WithTimezone(loc),
		WithMaxSummaryFactsPerDay(3),
		WithAsyncLongTermCompaction(false),
	)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	todayMsg := message.NewMsg("user", "today", "user")
	if err := mem.Add(ctx, todayMsg); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(shortDir, oldDate+".md")); !os.IsNotExist(err) {
		t.Fatalf("expected old short-term file removed, err=%v", err)
	}
	ltPath := filepath.Join(dir, "long-term", oldDate+".md")
	if _, err := os.Stat(ltPath); err != nil {
		t.Fatalf("expected long-term file for promoted day: %v", err)
	}
	msgs := mem.GetMessages()
	if len(msgs) < 2 {
		t.Fatalf("expected at least today + summary, got %d", len(msgs))
	}
}

func TestMarkdownTieredMemory_Marks(t *testing.T) {
	dir := t.TempDir()
	mem, err := NewMarkdownTieredMemory(WithMarkdownBasePath(dir), WithShortTermDays(3))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	m1 := message.NewMsg("user", "marked", "user")
	m2 := message.NewMsg("user", "plain", "user")
	if err := mem.AddWithMarks(ctx, []*message.Msg{m1}, []string{"important"}); err != nil {
		t.Fatal(err)
	}
	if err := mem.Add(ctx, m2); err != nil {
		t.Fatal(err)
	}
	filtered, err := mem.GetMemory(ctx, "important", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 1 {
		t.Fatalf("expected 1 marked message, got %d", len(filtered))
	}
	n, err := mem.DeleteByMark(ctx, []string{"important"})
	if err != nil || n != 1 {
		t.Fatalf("delete by mark: n=%d err=%v", n, err)
	}
	if mem.Size() != 1 {
		t.Fatalf("expected size 1 after delete by mark, got %d", mem.Size())
	}
}

func TestMarkdownTieredMemory_AgentsMD(t *testing.T) {
	dir := t.TempDir()
	mem, err := NewMarkdownTieredMemory(WithMarkdownBasePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	agentsPath := filepath.Join(dir, agentsMDFilename)
	if _, err := os.Stat(agentsPath); err != nil {
		t.Fatalf("expected AGENTS.md created: %v", err)
	}

	ctx := context.Background()
	if err := mem.Add(ctx, message.NewMsg("user", "hello", "user")); err != nil {
		t.Fatal(err)
	}
	msgs, err := mem.GetMemory(ctx, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("empty AGENTS.md: expected 1 message, got %d", len(msgs))
	}

	content := "Always reply in Chinese. Prefer concise answers."
	if err := os.WriteFile(agentsPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	msgs, err = mem.GetMemory(ctx, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected system + user, got %d", len(msgs))
	}
	if msgs[0].Role != "system" || msgs[0].GetTextContent() != content {
		t.Fatalf("unexpected system prompt: role=%q content=%q", msgs[0].Role, msgs[0].GetTextContent())
	}
	if src, _ := msgs[0].Metadata["source"].(string); src != agentsMDSourceMeta {
		t.Fatalf("expected source %q, got %q", agentsMDSourceMeta, src)
	}

	strs := mem.ToStrList()
	if len(strs) != 2 || strs[0] != content {
		t.Fatalf("ToStrList: %v", strs)
	}

	if err := mem.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(agentsPath); err != nil {
		t.Fatalf("Clear must keep AGENTS.md: %v", err)
	}
	msgs, err = mem.GetMemory(ctx, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].GetTextContent() != content {
		t.Fatalf("after clear expected only system prompt, got %+v", msgs)
	}
}

func TestMarkdownTieredMemory_UpdateCompressedSummaryNoop(t *testing.T) {
	dir := t.TempDir()
	mem, err := NewMarkdownTieredMemory(WithMarkdownBasePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := mem.UpdateCompressedSummary(context.Background(), "ignored"); err != nil {
		t.Fatal(err)
	}
	msgs, err := mem.GetMemory(context.Background(), "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 0 {
		t.Fatalf("prependSummary should not inject meta summary, got %d msgs", len(msgs))
	}
}

func TestNoopCompressor_MaxFacts(t *testing.T) {
	c := NewNoopCompressor(2)
	msgs := []*message.Msg{
		message.NewMsg("user", "one", "user"),
		message.NewMsg("user", "two", "user"),
		message.NewMsg("user", "three", "user"),
	}
	out, err := c.Compress(context.Background(), msgs)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 {
		t.Fatalf("expected 2 facts, got %d", len(out))
	}
	if out[0].GetTextContent() != "two" || out[1].GetTextContent() != "three" {
		t.Fatalf("unexpected facts: %q, %q", out[0].GetTextContent(), out[1].GetTextContent())
	}
}

func TestMarkdownCodec_RoundTrip(t *testing.T) {
	msg := message.NewMsg("assistant", "hello", "assistant")
	msg.Metadata = map[string]any{"extra": true}
	section, err := encodeMsgSection(msg, []string{"a"}, tierShortTerm, kindMessage, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	msgs, marks, err := decodeMsgSections(section)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || marks[0][0] != "a" {
		t.Fatalf("round trip failed: %+v %+v", msgs, marks)
	}
	if msgs[0].GetTextContent() != "hello" {
		t.Fatalf("content mismatch: %q", msgs[0].GetTextContent())
	}
}
