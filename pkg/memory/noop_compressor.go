package memory

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/vearne/agentscope-go/internal/utils"
	"github.com/vearne/agentscope-go/pkg/message"
)

const noopSummaryMaxChars = 8192

// NoopCompressor turns messages into summary facts without calling an LLM.
type NoopCompressor struct {
	MaxFacts int
}

// NewNoopCompressor creates a compressor that emits up to maxFacts summaries.
func NewNoopCompressor(maxFacts int) *NoopCompressor {
	if maxFacts <= 0 {
		maxFacts = 10
	}
	return &NoopCompressor{MaxFacts: maxFacts}
}

// Compress implements MemoryCompressor.
func (c *NoopCompressor) Compress(_ context.Context, msgs []*message.Msg) ([]*message.Msg, error) {
	if len(msgs) == 0 {
		return nil, nil
	}
	max := c.MaxFacts
	if max <= 0 {
		max = 10
	}
	start := 0
	if len(msgs) > max {
		start = len(msgs) - max
	}
	selected := msgs[start:]
	out := make([]*message.Msg, 0, len(selected))
	for _, src := range selected {
		text := strings.TrimSpace(src.GetTextContent())
		if text == "" {
			text = fmt.Sprintf("[%s/%s message without text]", src.Role, src.Name)
		}
		if len(text) > noopSummaryMaxChars {
			text = text[:noopSummaryMaxChars] + "…"
		}
		summary := message.NewMsg("memory", text, "assistant")
		summary.ID = utils.ShortUUID()
		summary.Timestamp = time.Now().Format("2006-01-02 15:04:05.000")
		if summary.Metadata == nil {
			summary.Metadata = make(map[string]any)
		}
		summary.Metadata["tier"] = tierLongTerm
		summary.Metadata["kind"] = kindSummary
		summary.Metadata["source_id"] = src.ID
		out = append(out, summary)
	}
	return out, nil
}

// boundedCompressor enforces a maximum number of summary facts from any compressor.
type boundedCompressor struct {
	inner MemoryCompressor
	max   int
}

func (b *boundedCompressor) Compress(ctx context.Context, msgs []*message.Msg) ([]*message.Msg, error) {
	out, err := b.inner.Compress(ctx, msgs)
	if err != nil {
		return nil, err
	}
	if b.max > 0 && len(out) > b.max {
		out = out[len(out)-b.max:]
	}
	return out, nil
}
