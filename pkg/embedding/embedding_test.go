package embedding

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestOpenAIEmbedding_Batching(t *testing.T) {
	var requests atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/v1/embeddings" || r.Header.Get("Authorization") != "Bearer k" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var body struct {
			Model      string   `json:"model"`
			Input      []string `json:"input"`
			Dimensions int      `json:"dimensions"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Dimensions != 3 {
			http.Error(w, "missing dimensions", http.StatusBadRequest)
			return
		}
		type item struct {
			Index     int       `json:"index"`
			Embedding []float64 `json:"embedding"`
		}
		var data []item
		// reply in reverse order to exercise index handling
		for i := len(body.Input) - 1; i >= 0; i-- {
			data = append(data, item{Index: i, Embedding: []float64{float64(len(body.Input[i])), 0, 1}})
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"data": data})
	}))
	defer ts.Close()

	m := NewOpenAIEmbedding("text-embedding-3-small", "k", ts.URL+"/v1/", WithBatchSize(2), WithDimensions(3))
	vecs, err := m.Embed(context.Background(), []string{"a", "bb", "ccc"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if requests.Load() != 2 {
		t.Fatalf("expected 2 batched requests, got %d", requests.Load())
	}
	for i, want := range []float64{1, 2, 3} {
		if vecs[i][0] != want {
			t.Fatalf("vector %d out of order: %v", i, vecs)
		}
	}
}

func TestOpenAIEmbedding_Error(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "quota", http.StatusTooManyRequests)
	}))
	defer ts.Close()
	_, err := NewOpenAIEmbedding("m", "k", ts.URL).Embed(context.Background(), []string{"x"})
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("expected API error, got %v", err)
	}
}

func TestGeminiEmbedding(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta/models/gemini-embedding-001:batchEmbedContents" || r.Header.Get("x-goog-api-key") != "g" {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		var body struct {
			Requests []json.RawMessage `json:"requests"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		var embs []map[string]interface{}
		for range body.Requests {
			embs = append(embs, map[string]interface{}{"values": []float64{0.5, 0.5}})
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"embeddings": embs})
	}))
	defer ts.Close()

	vecs, err := NewGeminiEmbedding("gemini-embedding-001", "g", ts.URL).Embed(context.Background(), []string{"a", "b"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(vecs) != 2 || vecs[1][0] != 0.5 {
		t.Fatalf("unexpected vectors: %v", vecs)
	}
}

func TestCosineSimilarity(t *testing.T) {
	if s := CosineSimilarity([]float64{1, 0}, []float64{1, 0}); math.Abs(s-1) > 1e-9 {
		t.Fatalf("identical vectors: %v", s)
	}
	if s := CosineSimilarity([]float64{1, 0}, []float64{0, 1}); s != 0 {
		t.Fatalf("orthogonal vectors: %v", s)
	}
	if s := CosineSimilarity([]float64{1}, []float64{1, 2}); s != 0 {
		t.Fatalf("length mismatch should be 0: %v", s)
	}
}
