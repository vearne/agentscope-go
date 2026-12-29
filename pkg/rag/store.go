package rag

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"sync"

	"github.com/vearne/agentscope-go/pkg/embedding"
)

// VectorStore persists embedded documents and searches them by similarity.
type VectorStore interface {
	// Add inserts or replaces documents (by ID); each must carry a Vector.
	Add(ctx context.Context, docs []Document) error
	// Search returns up to limit documents ordered by descending Score.
	Search(ctx context.Context, vector []float64, limit int) ([]Document, error)
	Delete(ctx context.Context, ids ...string) error
}

// InMemoryVectorStore is a brute-force cosine-similarity store, suitable for
// up to tens of thousands of chunks. It can be saved to and loaded from JSON.
type InMemoryVectorStore struct {
	mu    sync.RWMutex
	docs  map[string]Document
	order []string
}

func NewInMemoryVectorStore() *InMemoryVectorStore {
	return &InMemoryVectorStore{docs: make(map[string]Document)}
}

func (s *InMemoryVectorStore) Add(_ context.Context, docs []Document) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range docs {
		if len(d.Vector) == 0 {
			return fmt.Errorf("document %q has no vector", d.ID)
		}
		if _, exists := s.docs[d.ID]; !exists {
			s.order = append(s.order, d.ID)
		}
		s.docs[d.ID] = d
	}
	return nil
}

func (s *InMemoryVectorStore) Search(_ context.Context, vector []float64, limit int) ([]Document, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	results := make([]Document, 0, len(s.docs))
	for _, id := range s.order {
		d := s.docs[id]
		d.Score = embedding.CosineSimilarity(vector, d.Vector)
		results = append(results, d)
	}
	sort.SliceStable(results, func(i, j int) bool { return results[i].Score > results[j].Score })
	if limit > 0 && len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}

func (s *InMemoryVectorStore) Delete(_ context.Context, ids ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	remove := make(map[string]bool, len(ids))
	for _, id := range ids {
		remove[id] = true
		delete(s.docs, id)
	}
	kept := s.order[:0]
	for _, id := range s.order {
		if !remove[id] {
			kept = append(kept, id)
		}
	}
	s.order = kept
	return nil
}

// Len returns the number of stored documents.
func (s *InMemoryVectorStore) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.docs)
}

// Save writes all documents (with vectors) to a JSON file.
func (s *InMemoryVectorStore) Save(path string) error {
	s.mu.RLock()
	docs := make([]Document, 0, len(s.order))
	for _, id := range s.order {
		docs = append(docs, s.docs[id])
	}
	s.mu.RUnlock()
	data, err := json.Marshal(docs)
	if err != nil {
		return fmt.Errorf("marshal vector store: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write vector store: %w", err)
	}
	return nil
}

// Load adds documents previously written by Save.
func (s *InMemoryVectorStore) Load(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read vector store: %w", err)
	}
	var docs []Document
	if err := json.Unmarshal(data, &docs); err != nil {
		return fmt.Errorf("parse vector store: %w", err)
	}
	return s.Add(context.Background(), docs)
}
