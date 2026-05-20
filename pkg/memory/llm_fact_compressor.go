package memory

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/vearne/agentscope-go/internal/utils"
	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/message"
	"github.com/vearne/agentscope-go/pkg/model"
)

const defaultFactCompressionPrompt = `Extract independent factual memories from the conversation below.
Each fact must be one concise line about goals, decisions, preferences, or task state.
Output ONLY lines starting with "- " (dash space). Do not include any other text.`

// LLMFactCompressor uses an LLM to produce multiple long-term summary facts.
type LLMFactCompressor struct {
	model    model.ChatModelBase
	fmt      formatter.FormatterBase
	prompt   string
	maxFacts int
}

// LLMFactCompressorOption configures LLMFactCompressor.
type LLMFactCompressorOption func(*LLMFactCompressor)

// WithLLMFactPrompt sets a custom compression prompt (use %%d for max facts if needed).
func WithLLMFactPrompt(prompt string) LLMFactCompressorOption {
	return func(c *LLMFactCompressor) {
		c.prompt = prompt
	}
}

// WithLLMFactMaxFacts sets the maximum facts requested from the model.
func WithLLMFactMaxFacts(max int) LLMFactCompressorOption {
	return func(c *LLMFactCompressor) {
		c.maxFacts = max
	}
}

// NewLLMFactCompressor creates a compressor backed by a chat model.
func NewLLMFactCompressor(m model.ChatModelBase, f formatter.FormatterBase, opts ...LLMFactCompressorOption) *LLMFactCompressor {
	c := &LLMFactCompressor{
		model:    m,
		fmt:      f,
		prompt:   defaultFactCompressionPrompt,
		maxFacts: 10,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Compress implements MemoryCompressor.
func (c *LLMFactCompressor) Compress(ctx context.Context, msgs []*message.Msg) ([]*message.Msg, error) {
	if len(msgs) == 0 {
		return nil, nil
	}
	maxFacts := c.maxFacts
	if maxFacts <= 0 {
		maxFacts = 10
	}
	header := fmt.Sprintf("%s\n\nExtract at most %d facts.\n\n--- Conversation ---\n", c.prompt, maxFacts)
	sumMsg := message.NewMsg("user", header, "user")
	compressMsgs := append([]*message.Msg{sumMsg}, msgs...)

	formatted, err := c.fmt.Format(compressMsgs)
	if err != nil {
		return nil, fmt.Errorf("format messages: %w", err)
	}
	resp, err := c.model.Call(ctx, formatted)
	if err != nil {
		return nil, fmt.Errorf("model call: %w", err)
	}
	facts := parseFactLines(resp.GetTextContent())
	if len(facts) == 0 {
		log.Printf("[LLMFactCompressor] no facts parsed, falling back to single summary")
		text := strings.TrimSpace(resp.GetTextContent())
		if text == "" {
			return NewNoopCompressor(maxFacts).Compress(ctx, msgs)
		}
		facts = []string{text}
	}
	if len(facts) > maxFacts {
		facts = facts[len(facts)-maxFacts:]
	}
	out := make([]*message.Msg, 0, len(facts))
	for _, fact := range facts {
		sum := message.NewMsg("memory", fact, "assistant")
		sum.ID = utils.ShortUUID()
		sum.Timestamp = time.Now().Format("2006-01-02 15:04:05.000")
		if sum.Metadata == nil {
			sum.Metadata = make(map[string]any)
		}
		sum.Metadata["tier"] = tierLongTerm
		sum.Metadata["kind"] = kindSummary
		out = append(out, sum)
	}
	return out, nil
}

func parseFactLines(text string) []string {
	var facts []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "- ") {
			facts = append(facts, strings.TrimSpace(strings.TrimPrefix(line, "- ")))
			continue
		}
		if len(facts) > 0 {
			facts[len(facts)-1] += " " + line
		}
	}
	return facts
}
