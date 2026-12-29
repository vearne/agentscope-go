package rag

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/vearne/agentscope-go/pkg/embedding"
	"github.com/vearne/agentscope-go/pkg/tool"
)

// Retriever finds documents relevant to a query.
type Retriever interface {
	Retrieve(ctx context.Context, query string, limit int) ([]Document, error)
}

// KnowledgeBase chunks, embeds and stores documents, and retrieves the most
// relevant chunks for a query.
type KnowledgeBase struct {
	embedder       embedding.EmbeddingModel
	store          VectorStore
	chunker        Chunker
	scoreThreshold float64
}

// KnowledgeOption customizes a KnowledgeBase.
type KnowledgeOption func(*KnowledgeBase)

// WithChunker replaces the default TextChunker(800, 100).
func WithChunker(c Chunker) KnowledgeOption {
	return func(kb *KnowledgeBase) { kb.chunker = c }
}

// WithScoreThreshold drops results whose similarity is below threshold.
func WithScoreThreshold(threshold float64) KnowledgeOption {
	return func(kb *KnowledgeBase) { kb.scoreThreshold = threshold }
}

// NewKnowledgeBase creates a knowledge base; a nil store uses an in-memory store.
func NewKnowledgeBase(embedder embedding.EmbeddingModel, store VectorStore, opts ...KnowledgeOption) *KnowledgeBase {
	if store == nil {
		store = NewInMemoryVectorStore()
	}
	kb := &KnowledgeBase{
		embedder: embedder,
		store:    store,
		chunker:  NewTextChunker(0, 0),
	}
	for _, o := range opts {
		o(kb)
	}
	return kb
}

// Store returns the underlying vector store.
func (kb *KnowledgeBase) Store() VectorStore { return kb.store }

// AddDocuments chunks, embeds and stores the documents, returning the number
// of chunks added.
func (kb *KnowledgeBase) AddDocuments(ctx context.Context, docs ...Document) (int, error) {
	var chunks []Document
	for _, d := range docs {
		chunks = append(chunks, kb.chunker.Chunk(d)...)
	}
	if len(chunks) == 0 {
		return 0, nil
	}
	texts := make([]string, len(chunks))
	for i, c := range chunks {
		texts[i] = c.Content
	}
	vecs, err := kb.embedder.Embed(ctx, texts)
	if err != nil {
		return 0, fmt.Errorf("embed chunks: %w", err)
	}
	if len(vecs) != len(chunks) {
		return 0, fmt.Errorf("embed chunks: expected %d vectors, got %d", len(chunks), len(vecs))
	}
	for i := range chunks {
		chunks[i].Vector = vecs[i]
	}
	if err := kb.store.Add(ctx, chunks); err != nil {
		return 0, fmt.Errorf("store chunks: %w", err)
	}
	return len(chunks), nil
}

// AddText is a shortcut for adding a single text document.
func (kb *KnowledgeBase) AddText(ctx context.Context, text string, metadata map[string]interface{}) (int, error) {
	return kb.AddDocuments(ctx, NewDocument(text, metadata))
}

// Retrieve returns up to limit chunks most similar to query.
func (kb *KnowledgeBase) Retrieve(ctx context.Context, query string, limit int) ([]Document, error) {
	vecs, err := kb.embedder.Embed(ctx, []string{query})
	if err != nil {
		return nil, fmt.Errorf("embed query: %w", err)
	}
	if len(vecs) != 1 {
		return nil, fmt.Errorf("embed query: expected 1 vector, got %d", len(vecs))
	}
	docs, err := kb.store.Search(ctx, vecs[0], limit)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	if kb.scoreThreshold > 0 {
		kept := docs[:0]
		for _, d := range docs {
			if d.Score >= kb.scoreThreshold {
				kept = append(kept, d)
			}
		}
		docs = kept
	}
	return docs, nil
}

// FormatDocuments renders retrieved documents as numbered, source-tagged text.
func FormatDocuments(docs []Document) string {
	var sb strings.Builder
	for i, d := range docs {
		fmt.Fprintf(&sb, "[%d]", i+1)
		if src, ok := d.Metadata["source"].(string); ok && src != "" {
			fmt.Fprintf(&sb, " (source: %s)", src)
		}
		fmt.Fprintf(&sb, " score=%.3f\n%s\n\n", d.Score, d.Content)
	}
	return strings.TrimSpace(sb.String())
}

// RegisterRetrieveTool exposes r as a tool so the agent can decide when to
// search the knowledge base. Empty name/description use defaults.
func RegisterRetrieveTool(tk *tool.Toolkit, r Retriever, name, description string, defaultLimit int) error {
	if name == "" {
		name = "retrieve_knowledge"
	}
	if description == "" {
		description = "Search the knowledge base and return the passages most relevant to the query."
	}
	if defaultLimit <= 0 {
		defaultLimit = 5
	}
	params := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"query": map[string]interface{}{"type": "string", "description": "What to search for"},
			"limit": map[string]interface{}{"type": "integer", "description": "Maximum number of passages to return"},
		},
		"required": []string{"query"},
	}
	return tk.Register(name, description, params, func(ctx context.Context, args map[string]interface{}) (*tool.ToolResponse, error) {
		query, _ := args["query"].(string)
		if strings.TrimSpace(query) == "" {
			return tool.NewErrorResponse("query is required"), nil
		}
		limit := defaultLimit
		switch v := args["limit"].(type) {
		case float64:
			limit = int(v)
		case int:
			limit = v
		case json.Number:
			if n, err := v.Int64(); err == nil {
				limit = int(n)
			}
		}
		if limit <= 0 {
			limit = defaultLimit
		}
		docs, err := r.Retrieve(ctx, query, limit)
		if err != nil {
			return tool.NewErrorResponse(fmt.Sprintf("retrieve failed: %v", err)), nil
		}
		if len(docs) == 0 {
			return tool.NewToolResponse("No relevant passages found."), nil
		}
		return tool.NewToolResponse(FormatDocuments(docs)), nil
	})
}
