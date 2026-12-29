// Package rag implements retrieval-augmented generation: loading and chunking
// documents, storing their embeddings, and retrieving relevant chunks for agents.
package rag

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/vearne/agentscope-go/internal/utils"
)

// Document is a piece of text with metadata. After retrieval Score holds the
// similarity to the query.
type Document struct {
	ID       string                 `json:"id"`
	Content  string                 `json:"content"`
	Metadata map[string]interface{} `json:"metadata,omitempty"`
	Vector   []float64              `json:"vector,omitempty"`
	Score    float64                `json:"score,omitempty"`
}

// NewDocument creates a document with a generated ID.
func NewDocument(content string, metadata map[string]interface{}) Document {
	return Document{ID: utils.ShortUUID(), Content: content, Metadata: metadata}
}

// LoadTextFile reads a UTF-8 text/markdown file into a document whose
// metadata records the source path.
func LoadTextFile(path string) (Document, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Document{}, fmt.Errorf("read %s: %w", path, err)
	}
	return NewDocument(string(data), map[string]interface{}{"source": path}), nil
}

// LoadDir loads every file under dir (recursively) whose extension is in exts
// (e.g. ".md", ".txt"). An empty exts loads .txt and .md files.
func LoadDir(dir string, exts ...string) ([]Document, error) {
	if len(exts) == 0 {
		exts = []string{".txt", ".md"}
	}
	var docs []Document
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !slices.Contains(exts, strings.ToLower(filepath.Ext(path))) {
			return nil
		}
		doc, err := LoadTextFile(path)
		if err != nil {
			return err
		}
		docs = append(docs, doc)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load dir %s: %w", dir, err)
	}
	return docs, nil
}

// Chunker splits a document into smaller documents.
type Chunker interface {
	Chunk(doc Document) []Document
}

// TextChunker splits text into chunks of at most ChunkSize runes with Overlap
// runes shared between neighbours, preferring paragraph, line and sentence
// boundaries.
type TextChunker struct {
	ChunkSize int
	Overlap   int
}

// NewTextChunker creates a chunker; non-positive sizes fall back to 800/100.
func NewTextChunker(chunkSize, overlap int) *TextChunker {
	if chunkSize <= 0 {
		chunkSize = 800
	}
	if overlap < 0 || overlap >= chunkSize {
		overlap = min(100, chunkSize/4)
	}
	return &TextChunker{ChunkSize: chunkSize, Overlap: overlap}
}

var chunkSeparators = []string{"\n\n", "\n", "。", "！", "？", ". ", "! ", "? ", "；", "; ", "，", ", ", " "}

func (c *TextChunker) Chunk(doc Document) []Document {
	runes := []rune(doc.Content)
	var chunks []Document
	for start := 0; start < len(runes); {
		end := min(start+c.ChunkSize, len(runes))
		if end < len(runes) {
			end = start + bestBreak(runes[start:end], c.ChunkSize/2)
		}
		text := strings.TrimFunc(string(runes[start:end]), unicode.IsSpace)
		if text != "" {
			meta := make(map[string]interface{}, len(doc.Metadata)+2)
			for k, v := range doc.Metadata {
				meta[k] = v
			}
			meta["doc_id"] = doc.ID
			meta["chunk_index"] = len(chunks)
			chunks = append(chunks, Document{
				ID:       fmt.Sprintf("%s-%d", doc.ID, len(chunks)),
				Content:  text,
				Metadata: meta,
			})
		}
		if end >= len(runes) {
			break
		}
		next := end - c.Overlap
		if next <= start {
			next = end
		}
		start = next
	}
	return chunks
}

// bestBreak returns the cut position within window, preferring the latest
// high-priority separator located after minPos.
func bestBreak(window []rune, minPos int) int {
	s := string(window)
	for _, sep := range chunkSeparators {
		if i := strings.LastIndex(s, sep); i >= 0 {
			pos := len([]rune(s[:i+len(sep)]))
			if pos > minPos {
				return pos
			}
		}
	}
	return len(window)
}
