package memory

import (
	"context"
	"strings"
	"testing"

	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/message"
	"github.com/vearne/agentscope-go/pkg/model"
)

type mockFactModel struct {
	text string
}

func (m *mockFactModel) Call(_ context.Context, _ []model.FormattedMessage, _ ...model.CallOption) (*model.ChatResponse, error) {
	return model.NewChatResponse([]message.ContentBlock{message.NewTextBlock(m.text)}), nil
}

func (m *mockFactModel) Stream(_ context.Context, _ []model.FormattedMessage, _ ...model.CallOption) (<-chan model.ChatResponse, error) {
	return nil, nil
}

func (m *mockFactModel) ModelName() string { return "mock" }
func (m *mockFactModel) IsStream() bool    { return false }

func TestParseFactLines(t *testing.T) {
	text := "- User prefers Redis\n- Task: markdown memory\n"
	facts := parseFactLines(text)
	if len(facts) != 2 {
		t.Fatalf("expected 2 facts, got %d", len(facts))
	}
}

func TestLLMFactCompressor_Compress(t *testing.T) {
	m := &mockFactModel{text: "- Fact one\n- Fact two\n"}
	c := NewLLMFactCompressor(m, formatter.NewOpenAIChatFormatter(), WithLLMFactMaxFacts(5))
	out, err := c.Compress(context.Background(), []*message.Msg{
		message.NewMsg("user", "hello", "user"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 {
		t.Fatalf("expected 2 summaries, got %d", len(out))
	}
	if out[0].Metadata["kind"] != kindSummary {
		t.Fatalf("expected summary kind, got %v", out[0].Metadata["kind"])
	}
	if !strings.Contains(out[0].GetTextContent(), "Fact one") {
		t.Fatalf("unexpected text: %q", out[0].GetTextContent())
	}
}
