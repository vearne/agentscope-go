package memory

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/vearne/agentscope-go/pkg/message"
	"gopkg.in/yaml.v3"
)

const (
	// TierShortTerm is the metadata tier for recent full messages.
	TierShortTerm = "short_term"
	// TierLongTerm is the metadata tier for compressed summary facts.
	TierLongTerm = "long_term"
	// KindMessage is a full conversation message.
	KindMessage = "message"
	// KindSummary is a compressed long-term fact.
	KindSummary = "summary"

	tierShortTerm = TierShortTerm
	tierLongTerm  = TierLongTerm
	kindMessage   = KindMessage
	kindSummary   = KindSummary

	sectionDelimiter = "\n\n<!-- agentscope-msg -->\n\n"
	contentJSONMagic = "<!-- content-type: json -->\n"
)

type markdownFrontmatter struct {
	ID          string   `yaml:"id"`
	Role        string   `yaml:"role"`
	Name        string   `yaml:"name"`
	Timestamp   string   `yaml:"timestamp"`
	Marks       []string `yaml:"marks,omitempty"`
	Tier        string   `yaml:"tier,omitempty"`
	Kind        string   `yaml:"kind,omitempty"`
	SourceDate  string   `yaml:"source_date,omitempty"`
	SourceIDs   []string `yaml:"source_ids,omitempty"`
	ContentJSON bool     `yaml:"content_json,omitempty"`
}

// EncodeMsgSection serializes a message as a markdown section with YAML frontmatter.
func EncodeMsgSection(msg *message.Msg, marks []string, tier, kind, sourceDate string, sourceIDs []string) (string, error) {
	return encodeMsgSection(msg, marks, tier, kind, sourceDate, sourceIDs)
}

func encodeMsgSection(msg *message.Msg, marks []string, tier, kind, sourceDate string, sourceIDs []string) (string, error) {
	if msg == nil {
		return "", fmt.Errorf("encode nil message")
	}
	fm := markdownFrontmatter{
		ID:         msg.ID,
		Role:       msg.Role,
		Name:       msg.Name,
		Timestamp:  msg.Timestamp,
		Marks:      marks,
		Tier:       tier,
		Kind:       kind,
		SourceDate: sourceDate,
		SourceIDs:  sourceIDs,
	}
	body, contentJSON, err := encodeMsgBody(msg)
	if err != nil {
		return "", err
	}
	fm.ContentJSON = contentJSON

	metaBytes, err := yaml.Marshal(fm)
	if err != nil {
		return "", fmt.Errorf("marshal frontmatter: %w", err)
	}
	meta := strings.TrimSpace(string(metaBytes))
	return "---\n" + meta + "\n---\n" + body, nil
}

func encodeMsgBody(msg *message.Msg) (body string, contentJSON bool, err error) {
	if len(msg.Content) == 0 {
		return "", false, nil
	}
	if len(msg.Content) == 1 && message.IsTextBlock(msg.Content[0]) {
		return message.GetBlockText(msg.Content[0]), false, nil
	}
	payload := struct {
		Content  []message.ContentBlock `json:"content"`
		Metadata map[string]any         `json:"metadata,omitempty"`
	}{
		Content:  msg.Content,
		Metadata: msg.Metadata,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", false, fmt.Errorf("marshal content: %w", err)
	}
	return contentJSONMagic + string(data), true, nil
}

func decodeMsgSections(data string) ([]*message.Msg, [][]string, error) {
	data = strings.TrimSpace(data)
	if data == "" {
		return nil, nil, nil
	}
	parts := strings.Split(data, sectionDelimiter)
	msgs := make([]*message.Msg, 0, len(parts))
	allMarks := make([][]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		msg, marks, err := decodeMsgSection(part)
		if err != nil {
			return nil, nil, err
		}
		msgs = append(msgs, msg)
		allMarks = append(allMarks, marks)
	}
	return msgs, allMarks, nil
}

func decodeMsgSection(section string) (*message.Msg, []string, error) {
	section = strings.TrimSpace(section)
	if !strings.HasPrefix(section, "---") {
		return nil, nil, fmt.Errorf("section missing frontmatter delimiter")
	}
	rest := strings.TrimPrefix(section, "---")
	rest = strings.TrimPrefix(rest, "\n")
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return nil, nil, fmt.Errorf("section missing closing frontmatter delimiter")
	}
	metaYAML := rest[:end]
	body := strings.TrimSpace(rest[end+len("\n---"):])
	body = strings.TrimPrefix(body, "\n")

	var fm markdownFrontmatter
	if err := yaml.Unmarshal([]byte(metaYAML), &fm); err != nil {
		return nil, nil, fmt.Errorf("unmarshal frontmatter: %w", err)
	}
	msg, err := decodeMsgBody(fm, body)
	if err != nil {
		return nil, nil, err
	}
	applyFrontmatterMetadata(msg, fm)
	return msg, fm.Marks, nil
}

func decodeMsgBody(fm markdownFrontmatter, body string) (*message.Msg, error) {
	msg := &message.Msg{
		ID:        fm.ID,
		Role:      fm.Role,
		Name:      fm.Name,
		Timestamp: fm.Timestamp,
	}
	if fm.ContentJSON || strings.HasPrefix(body, contentJSONMagic) {
		raw := strings.TrimPrefix(body, contentJSONMagic)
		var payload struct {
			Content  []message.ContentBlock `json:"content"`
			Metadata map[string]any         `json:"metadata"`
		}
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			return nil, fmt.Errorf("unmarshal json content: %w", err)
		}
		msg.Content = payload.Content
		msg.Metadata = payload.Metadata
		return msg, nil
	}
	msg.SetContent(body)
	return msg, nil
}

func applyFrontmatterMetadata(msg *message.Msg, fm markdownFrontmatter) {
	if msg.Metadata == nil {
		msg.Metadata = make(map[string]any)
	}
	if fm.Tier != "" {
		msg.Metadata["tier"] = fm.Tier
	}
	if fm.Kind != "" {
		msg.Metadata["kind"] = fm.Kind
	}
	if fm.SourceDate != "" {
		msg.Metadata["source_date"] = fm.SourceDate
	}
	if len(fm.SourceIDs) > 0 {
		msg.Metadata["source_ids"] = fm.SourceIDs
	}
}

func joinMsgSections(sections []string) string {
	return strings.Join(sections, sectionDelimiter)
}
