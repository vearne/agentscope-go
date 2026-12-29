package rag

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/vearne/agentscope-go/pkg/agent"
	"github.com/vearne/agentscope-go/pkg/message"
	"github.com/vearne/agentscope-go/pkg/model"
)

const defaultKnowledgeTemplate = "<knowledge>\nThe following passages were retrieved from the knowledge base and may help answer the question. " +
	"Cite them when relevant and ignore them if unrelated.\n%s\n</knowledge>"

type middlewareConfig struct {
	limit    int
	template string
}

// MiddlewareOption customizes NewMiddleware.
type MiddlewareOption func(*middlewareConfig)

// WithRetrieveLimit sets how many passages are injected (default 5).
func WithRetrieveLimit(n int) MiddlewareOption {
	return func(c *middlewareConfig) { c.limit = n }
}

// WithKnowledgeTemplate sets the fmt template (with one %s) wrapping the passages.
func WithKnowledgeTemplate(tpl string) MiddlewareOption {
	return func(c *middlewareConfig) { c.template = tpl }
}

// NewMiddleware returns an agent middleware that retrieves passages for the
// latest user message once per reply and prepends them to that message in
// every model call of the reply. Memory is not modified.
func NewMiddleware(r Retriever, opts ...MiddlewareOption) agent.Middleware {
	cfg := &middlewareConfig{limit: 5, template: defaultKnowledgeTemplate}
	for _, o := range opts {
		o(cfg)
	}

	var (
		mu        sync.Mutex
		replyID   string
		knowledge string
	)
	return agent.Middleware{
		Name: "rag",
		Model: func(ctx context.Context, req *agent.ModelRequest, next agent.ModelHandler) (*model.ChatResponse, error) {
			idx := lastUserIndex(req.Messages)
			if idx < 0 {
				return next(ctx, req)
			}

			mu.Lock()
			cached, ok := knowledge, replyID == req.ReplyID
			mu.Unlock()
			if !ok {
				query := req.Messages[idx].GetTextContent()
				docs, err := r.Retrieve(ctx, query, cfg.limit)
				if err != nil {
					return nil, fmt.Errorf("rag retrieve: %w", err)
				}
				cached = ""
				if len(docs) > 0 {
					cached = fmt.Sprintf(cfg.template, FormatDocuments(docs))
				}
				mu.Lock()
				replyID, knowledge = req.ReplyID, cached
				mu.Unlock()
			}
			if cached == "" {
				return next(ctx, req)
			}

			augmented := req.Messages[idx].Clone()
			augmented.Content = append([]message.ContentBlock{message.NewTextBlock(cached)}, augmented.Content...)
			msgs := append([]*message.Msg{}, req.Messages...)
			msgs[idx] = augmented
			req.Messages = msgs
			return next(ctx, req)
		},
	}
}

func lastUserIndex(msgs []*message.Msg) int {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != "user" || strings.HasPrefix(msgs[i].GetTextContent(), "<system-reminder>") {
			continue
		}
		for _, b := range msgs[i].Content {
			if message.IsTextBlock(b) {
				return i
			}
		}
	}
	return -1
}
