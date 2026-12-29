package rag

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/vearne/agentscope-go/pkg/agent"
	"github.com/vearne/agentscope-go/pkg/message"
	"github.com/vearne/agentscope-go/pkg/model"
	"github.com/vearne/agentscope-go/pkg/tool"
)

// keywordEmbedder maps texts onto a fixed vocabulary of keyword counts.
type keywordEmbedder struct {
	vocab []string
	calls int
}

func (e *keywordEmbedder) Embed(_ context.Context, texts []string) ([][]float64, error) {
	e.calls++
	out := make([][]float64, len(texts))
	for i, t := range texts {
		v := make([]float64, len(e.vocab))
		lower := strings.ToLower(t)
		for j, w := range e.vocab {
			v[j] = float64(strings.Count(lower, w))
		}
		out[i] = v
	}
	return out, nil
}

func (e *keywordEmbedder) ModelName() string { return "keyword" }

func newEmbedder() *keywordEmbedder {
	return &keywordEmbedder{vocab: []string{"go", "python", "redis", "cache", "goroutine"}}
}

func TestTextChunker(t *testing.T) {
	text := strings.Repeat("第一段内容。", 30) + "\n\n" + strings.Repeat("second paragraph. ", 20)
	c := NewTextChunker(100, 20)
	chunks := c.Chunk(NewDocument(text, map[string]interface{}{"source": "a.md"}))
	if len(chunks) < 3 {
		t.Fatalf("expected several chunks, got %d", len(chunks))
	}
	for i, ch := range chunks {
		if n := utf8.RuneCountInString(ch.Content); n > 100 {
			t.Fatalf("chunk %d too long: %d", i, n)
		}
		if ch.Metadata["source"] != "a.md" || ch.Metadata["chunk_index"] != i {
			t.Fatalf("chunk metadata not propagated: %v", ch.Metadata)
		}
	}
	if !strings.HasSuffix(chunks[0].Content, "。") {
		t.Fatalf("expected chunk to end at sentence boundary, got %q", chunks[0].Content)
	}

	if got := c.Chunk(NewDocument("short", nil)); len(got) != 1 || got[0].Content != "short" {
		t.Fatalf("short doc: %v", got)
	}
	if got := c.Chunk(NewDocument("   ", nil)); len(got) != 0 {
		t.Fatalf("blank doc should produce no chunks: %v", got)
	}
}

func TestKnowledgeBase_RetrieveAndPersist(t *testing.T) {
	ctx := context.Background()
	store := NewInMemoryVectorStore()
	kb := NewKnowledgeBase(newEmbedder(), store, WithScoreThreshold(0.1))

	n, err := kb.AddDocuments(ctx,
		NewDocument("Go uses goroutine for concurrency.", map[string]interface{}{"source": "go.md"}),
		NewDocument("Redis is a cache server.", map[string]interface{}{"source": "redis.md"}),
		NewDocument("Python is popular.", nil),
	)
	if err != nil || n != 3 {
		t.Fatalf("AddDocuments: n=%d err=%v", n, err)
	}

	docs, err := kb.Retrieve(ctx, "how does a goroutine work", 2)
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if len(docs) != 1 || docs[0].Metadata["source"] != "go.md" {
		t.Fatalf("threshold/ranking wrong: %+v", docs)
	}

	path := filepath.Join(t.TempDir(), "store.json")
	if err := store.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded := NewInMemoryVectorStore()
	if err := loaded.Load(path); err != nil || loaded.Len() != 3 {
		t.Fatalf("Load: len=%d err=%v", loaded.Len(), err)
	}
	if err := loaded.Delete(ctx, docs[0].ID); err != nil || loaded.Len() != 2 {
		t.Fatalf("Delete: len=%d err=%v", loaded.Len(), err)
	}
}

func TestLoadDir(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "a.md"), []byte("alpha"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "sub", "b.txt"), []byte("beta"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "c.go"), []byte("package c"), 0o644)
	docs, err := LoadDir(dir)
	if err != nil || len(docs) != 2 {
		t.Fatalf("LoadDir: %d docs, err=%v", len(docs), err)
	}
}

func TestRegisterRetrieveTool(t *testing.T) {
	ctx := context.Background()
	kb := NewKnowledgeBase(newEmbedder(), nil)
	_, _ = kb.AddText(ctx, "Redis cache eviction uses LRU.", map[string]interface{}{"source": "redis.md"})

	tk := tool.NewToolkit()
	if err := RegisterRetrieveTool(tk, kb, "", "", 3); err != nil {
		t.Fatal(err)
	}
	resp, err := tk.Execute(ctx, "retrieve_knowledge", map[string]interface{}{"query": "redis cache"})
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := resp.Content.(string); !strings.Contains(s, "redis.md") || !strings.Contains(s, "LRU") {
		t.Fatalf("unexpected tool output: %v", resp.Content)
	}
	resp, _ = tk.Execute(ctx, "retrieve_knowledge", map[string]interface{}{})
	if !resp.IsError {
		t.Fatal("empty query should be an error")
	}
}

type captureModel struct {
	responses []*model.ChatResponse
	seen      [][]model.FormattedMessage
}

func (m *captureModel) Call(_ context.Context, msgs []model.FormattedMessage, _ ...model.CallOption) (*model.ChatResponse, error) {
	m.seen = append(m.seen, msgs)
	r := m.responses[0]
	m.responses = m.responses[1:]
	return r, nil
}

func (m *captureModel) Stream(context.Context, []model.FormattedMessage, ...model.CallOption) (<-chan model.ChatResponse, error) {
	return nil, nil
}
func (m *captureModel) ModelName() string { return "capture" }
func (m *captureModel) IsStream() bool    { return false }

type textFormatter struct{}

func (textFormatter) Format(msgs []*message.Msg) ([]model.FormattedMessage, error) {
	out := make([]model.FormattedMessage, len(msgs))
	for i, m := range msgs {
		out[i] = model.FormattedMessage{"role": m.Role, "content": m.GetTextContent()}
	}
	return out, nil
}

func TestMiddleware_InjectsKnowledgeOncePerReply(t *testing.T) {
	ctx := context.Background()
	emb := newEmbedder()
	kb := NewKnowledgeBase(emb, nil)
	_, _ = kb.AddText(ctx, "Redis cache keys expire with TTL.", map[string]interface{}{"source": "redis.md"})
	emb.calls = 0

	tk := tool.NewToolkit()
	_ = tk.Register("noop", "noop", map[string]interface{}{"type": "object"},
		func(context.Context, map[string]interface{}) (*tool.ToolResponse, error) {
			return tool.NewToolResponse("ok"), nil
		})

	m := &captureModel{responses: []*model.ChatResponse{
		model.NewChatResponse([]message.ContentBlock{message.NewToolUseBlock("t1", "noop", map[string]interface{}{})}),
		model.NewChatResponse([]message.ContentBlock{message.NewTextBlock("TTL")}),
	}}
	ag := agent.NewReActAgent(
		agent.WithReActModel(m),
		agent.WithReActFormatter(textFormatter{}),
		agent.WithReActToolkit(tk),
		agent.WithReActMiddleware(NewMiddleware(kb, WithRetrieveLimit(1))),
	)
	if _, err := ag.Reply(ctx, message.NewMsg("user", "how do redis cache keys expire", "user")); err != nil {
		t.Fatalf("Reply: %v", err)
	}

	if emb.calls != 1 {
		t.Fatalf("retrieval should run once per reply, got %d", emb.calls)
	}
	for i, msgs := range m.seen {
		first, _ := msgs[0]["content"].(string)
		if !strings.Contains(first, "<knowledge>") || !strings.Contains(first, "TTL") {
			t.Fatalf("call %d missing knowledge: %q", i, first)
		}
	}
	for _, msg := range ag.Memory().GetMessages() {
		if strings.Contains(msg.GetTextContent(), "<knowledge>") {
			t.Fatal("knowledge must not be persisted to memory")
		}
	}
}
