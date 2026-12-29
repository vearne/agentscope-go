// Package embedding provides text embedding models used for semantic search
// and retrieval-augmented generation.
package embedding

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

// EmbeddingModel converts texts into dense vectors.
type EmbeddingModel interface {
	// Embed returns one vector per input text, in input order.
	Embed(ctx context.Context, texts []string) ([][]float64, error)
	ModelName() string
}

// CosineSimilarity returns the cosine similarity of two vectors, or 0 when
// the lengths differ or either vector is zero.
func CosineSimilarity(a, b []float64) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

type config struct {
	dimensions int
	batchSize  int
	httpClient *http.Client
}

// Option customizes an embedding model.
type Option func(*config)

// WithDimensions requests vectors of the given size (models that support it).
func WithDimensions(n int) Option {
	return func(c *config) { c.dimensions = n }
}

// WithBatchSize limits how many texts are sent per request.
func WithBatchSize(n int) Option {
	return func(c *config) { c.batchSize = n }
}

// WithHTTPClient overrides the HTTP client.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *config) { c.httpClient = hc }
}

func newConfig(defaultBatch int, opts []Option) *config {
	c := &config{
		batchSize:  defaultBatch,
		httpClient: &http.Client{Timeout: 120 * time.Second},
	}
	for _, o := range opts {
		o(c)
	}
	if c.batchSize <= 0 {
		c.batchSize = defaultBatch
	}
	return c
}

func embedInBatches(ctx context.Context, texts []string, batchSize int,
	fn func(ctx context.Context, batch []string) ([][]float64, error)) ([][]float64, error) {
	out := make([][]float64, 0, len(texts))
	for start := 0; start < len(texts); start += batchSize {
		end := min(start+batchSize, len(texts))
		vecs, err := fn(ctx, texts[start:end])
		if err != nil {
			return nil, err
		}
		if len(vecs) != end-start {
			return nil, fmt.Errorf("embedding count mismatch: sent %d, got %d", end-start, len(vecs))
		}
		out = append(out, vecs...)
	}
	return out, nil
}

func postJSON(ctx context.Context, hc *http.Client, url string, headers map[string]string, body interface{}, out interface{}) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("http request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("API error %d: %s", resp.StatusCode, string(data))
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("parse response: %w", err)
	}
	return nil
}

// OpenAIEmbedding calls an OpenAI-compatible /embeddings endpoint. It also
// works with DashScope, Ollama, Zhipu, SiliconFlow and other compatible APIs.
type OpenAIEmbedding struct {
	modelName string
	apiKey    string
	baseURL   string
	cfg       *config
}

// NewOpenAIEmbedding creates an embedding model; an empty baseURL defaults to OpenAI.
func NewOpenAIEmbedding(modelName, apiKey, baseURL string, opts ...Option) *OpenAIEmbedding {
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	return &OpenAIEmbedding{
		modelName: modelName,
		apiKey:    apiKey,
		baseURL:   strings.TrimRight(baseURL, "/"),
		cfg:       newConfig(64, opts),
	}
}

// NewDashScopeEmbedding uses Alibaba Cloud DashScope (e.g. "text-embedding-v4").
func NewDashScopeEmbedding(modelName, apiKey string, opts ...Option) *OpenAIEmbedding {
	opts = append([]Option{WithBatchSize(10)}, opts...)
	return NewOpenAIEmbedding(modelName, apiKey, "https://dashscope.aliyuncs.com/compatible-mode/v1", opts...)
}

// NewOllamaEmbedding uses a local Ollama server (e.g. "nomic-embed-text").
// An empty baseURL defaults to http://localhost:11434/v1.
func NewOllamaEmbedding(modelName, baseURL string, opts ...Option) *OpenAIEmbedding {
	if baseURL == "" {
		baseURL = "http://localhost:11434/v1"
	}
	return NewOpenAIEmbedding(modelName, "ollama", baseURL, opts...)
}

func (m *OpenAIEmbedding) ModelName() string { return m.modelName }

func (m *OpenAIEmbedding) Embed(ctx context.Context, texts []string) ([][]float64, error) {
	return embedInBatches(ctx, texts, m.cfg.batchSize, m.embedBatch)
}

func (m *OpenAIEmbedding) embedBatch(ctx context.Context, batch []string) ([][]float64, error) {
	body := map[string]interface{}{
		"model":           m.modelName,
		"input":           batch,
		"encoding_format": "float",
	}
	if m.cfg.dimensions > 0 {
		body["dimensions"] = m.cfg.dimensions
	}
	var resp struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	headers := map[string]string{"Authorization": "Bearer " + m.apiKey}
	if err := postJSON(ctx, m.cfg.httpClient, m.baseURL+"/embeddings", headers, body, &resp); err != nil {
		return nil, fmt.Errorf("openai embedding: %w", err)
	}
	vecs := make([][]float64, len(batch))
	for i, d := range resp.Data {
		idx := d.Index
		if idx < 0 || idx >= len(batch) {
			idx = i
		}
		vecs[idx] = d.Embedding
	}
	for i, v := range vecs {
		if v == nil {
			return nil, fmt.Errorf("openai embedding: missing vector for input %d", i)
		}
	}
	return vecs, nil
}

// GeminiEmbedding calls the Gemini batchEmbedContents API.
type GeminiEmbedding struct {
	modelName string
	apiKey    string
	baseURL   string
	cfg       *config
}

// NewGeminiEmbedding creates a Gemini embedding model (e.g. "gemini-embedding-001").
func NewGeminiEmbedding(modelName, apiKey, baseURL string, opts ...Option) *GeminiEmbedding {
	if baseURL == "" {
		baseURL = "https://generativelanguage.googleapis.com"
	}
	return &GeminiEmbedding{
		modelName: modelName,
		apiKey:    apiKey,
		baseURL:   strings.TrimRight(baseURL, "/"),
		cfg:       newConfig(100, opts),
	}
}

func (m *GeminiEmbedding) ModelName() string { return m.modelName }

func (m *GeminiEmbedding) Embed(ctx context.Context, texts []string) ([][]float64, error) {
	return embedInBatches(ctx, texts, m.cfg.batchSize, m.embedBatch)
}

func (m *GeminiEmbedding) embedBatch(ctx context.Context, batch []string) ([][]float64, error) {
	modelPath := "models/" + strings.TrimPrefix(m.modelName, "models/")
	requests := make([]map[string]interface{}, len(batch))
	for i, text := range batch {
		r := map[string]interface{}{
			"model":   modelPath,
			"content": map[string]interface{}{"parts": []map[string]string{{"text": text}}},
		}
		if m.cfg.dimensions > 0 {
			r["outputDimensionality"] = m.cfg.dimensions
		}
		requests[i] = r
	}
	var resp struct {
		Embeddings []struct {
			Values []float64 `json:"values"`
		} `json:"embeddings"`
	}
	url := fmt.Sprintf("%s/v1beta/%s:batchEmbedContents", m.baseURL, modelPath)
	headers := map[string]string{"x-goog-api-key": m.apiKey}
	if err := postJSON(ctx, m.cfg.httpClient, url, headers, map[string]interface{}{"requests": requests}, &resp); err != nil {
		return nil, fmt.Errorf("gemini embedding: %w", err)
	}
	vecs := make([][]float64, len(resp.Embeddings))
	for i, e := range resp.Embeddings {
		vecs[i] = e.Values
	}
	return vecs, nil
}
