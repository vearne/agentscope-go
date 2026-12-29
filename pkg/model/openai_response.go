package model

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/vearne/agentscope-go/internal/utils"
	"github.com/vearne/agentscope-go/pkg/message"
)

// OpenAIResponseModel talks to the OpenAI Responses API (/v1/responses). It
// accepts messages produced by formatter.NewOpenAIChatFormatter() and converts
// them into Responses input items, so it is a drop-in replacement for
// OpenAIChatModel with reasoning-summary support.
type OpenAIResponseModel struct {
	modelName       string
	apiKey          string
	baseURL         string
	stream          bool
	httpClient      *http.Client
	config          *ModelConfig
	reasoningEffort string
	reasoningSum    string
	store           *bool
}

type OpenAIResponseOption func(*OpenAIResponseModel)

func NewOpenAIResponseModel(modelName, apiKey, baseURL string, stream bool, opts ...OpenAIResponseOption) *OpenAIResponseModel {
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	m := &OpenAIResponseModel{
		modelName:  modelName,
		apiKey:     apiKey,
		baseURL:    strings.TrimRight(baseURL, "/"),
		stream:     stream,
		httpClient: &http.Client{Timeout: 300 * time.Second},
		config:     &ModelConfig{},
	}
	for _, o := range opts {
		o(m)
	}
	return m
}

func WithResponseTemperature(temp float64) OpenAIResponseOption {
	return func(m *OpenAIResponseModel) { m.config.Temperature = &temp }
}

func WithResponseTopP(topP float64) OpenAIResponseOption {
	return func(m *OpenAIResponseModel) { m.config.TopP = &topP }
}

// WithResponseMaxOutputTokens maps to max_output_tokens.
func WithResponseMaxOutputTokens(n int) OpenAIResponseOption {
	return func(m *OpenAIResponseModel) { m.config.MaxTokens = &n }
}

// WithReasoning sets reasoning.effort ("minimal", "low", "medium", "high") and
// reasoning.summary ("auto", "concise", "detailed"; empty to omit).
func WithReasoning(effort, summary string) OpenAIResponseOption {
	return func(m *OpenAIResponseModel) {
		m.reasoningEffort = effort
		m.reasoningSum = summary
	}
}

// WithResponseStore controls whether OpenAI stores the response server-side.
func WithResponseStore(store bool) OpenAIResponseOption {
	return func(m *OpenAIResponseModel) { m.store = &store }
}

func WithResponseExtraBody(extra map[string]interface{}) OpenAIResponseOption {
	return func(m *OpenAIResponseModel) { m.config.ExtraBody = extra }
}

func (m *OpenAIResponseModel) ModelName() string { return m.modelName }
func (m *OpenAIResponseModel) IsStream() bool    { return m.stream }

func (m *OpenAIResponseModel) Call(ctx context.Context, messages []FormattedMessage, opts ...CallOption) (*ChatResponse, error) {
	resp, err := m.do(ctx, messages, opts, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	return parseResponsesOutput(raw), nil
}

func (m *OpenAIResponseModel) Stream(ctx context.Context, messages []FormattedMessage, opts ...CallOption) (<-chan ChatResponse, error) {
	resp, err := m.do(ctx, messages, opts, true)
	if err != nil {
		return nil, err
	}
	ch := make(chan ChatResponse, 64)
	go consumeResponsesStream(resp.Body, ch)
	return ch, nil
}

func (m *OpenAIResponseModel) do(ctx context.Context, messages []FormattedMessage, opts []CallOption, stream bool) (*http.Response, error) {
	var opt CallOption
	if len(opts) > 0 {
		opt = opts[0]
	}
	bodyJSON, err := json.Marshal(m.buildRequestBody(messages, opt, stream))
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.baseURL+"/responses", bytes.NewReader(bodyJSON))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+m.apiKey)
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return nil, fmt.Errorf("API error %d: %s", resp.StatusCode, string(data))
	}
	return resp, nil
}

func (m *OpenAIResponseModel) buildRequestBody(messages []FormattedMessage, opt CallOption, stream bool) map[string]interface{} {
	body := map[string]interface{}{
		"model":  m.modelName,
		"input":  chatMessagesToResponsesInput(messages),
		"stream": stream,
	}
	if v := configValueFloat64(m.config.Temperature, opt.Temperature); v != nil {
		body["temperature"] = *v
	}
	if v := configValueFloat64(m.config.TopP, opt.TopP); v != nil {
		body["top_p"] = *v
	}
	if v := configValueInt(m.config.MaxTokens, opt.MaxTokens); v != nil {
		body["max_output_tokens"] = *v
	}
	if m.reasoningEffort != "" || m.reasoningSum != "" {
		r := map[string]interface{}{}
		if m.reasoningEffort != "" {
			r["effort"] = m.reasoningEffort
		}
		if m.reasoningSum != "" {
			r["summary"] = m.reasoningSum
		}
		body["reasoning"] = r
	}
	if m.store != nil {
		body["store"] = *m.store
	}
	if opt.User != nil {
		body["user"] = *opt.User
	}
	if len(opt.Tools) > 0 {
		tools := make([]map[string]interface{}, len(opt.Tools))
		for i, t := range opt.Tools {
			tools[i] = map[string]interface{}{
				"type":        "function",
				"name":        t.Function.Name,
				"description": t.Function.Description,
				"parameters":  t.Function.Parameters,
			}
		}
		body["tools"] = tools
	}
	switch opt.ToolChoice {
	case "":
	case "auto", "none", "required":
		body["tool_choice"] = opt.ToolChoice
	default:
		body["tool_choice"] = map[string]interface{}{"type": "function", "name": opt.ToolChoice}
	}
	for k, v := range m.config.ExtraBody {
		if _, exists := body[k]; !exists {
			body[k] = v
		}
	}
	for k, v := range opt.ExtraBody {
		if _, exists := body[k]; !exists {
			body[k] = v
		}
	}
	return body
}

// chatMessagesToResponsesInput converts Chat Completions messages into
// Responses API input items.
func chatMessagesToResponsesInput(messages []FormattedMessage) []map[string]interface{} {
	var items []map[string]interface{}
	for _, msg := range messages {
		role, _ := msg["role"].(string)
		switch role {
		case "tool":
			callID, _ := msg["tool_call_id"].(string)
			items = append(items, map[string]interface{}{
				"type":    "function_call_output",
				"call_id": callID,
				"output":  contentAsText(msg["content"]),
			})
			continue
		case "assistant":
			if text := contentAsText(msg["content"]); text != "" {
				items = append(items, map[string]interface{}{"role": "assistant", "content": text})
			}
			for _, tc := range toolCallsOf(msg["tool_calls"]) {
				fn, _ := tc["function"].(map[string]interface{})
				name, _ := fn["name"].(string)
				args, _ := fn["arguments"].(string)
				id, _ := tc["id"].(string)
				items = append(items, map[string]interface{}{
					"type":      "function_call",
					"call_id":   id,
					"name":      name,
					"arguments": args,
				})
			}
			continue
		}
		items = append(items, map[string]interface{}{
			"role":    role,
			"content": convertInputContent(msg["content"]),
		})
	}
	return items
}

func toolCallsOf(v interface{}) []map[string]interface{} {
	var out []map[string]interface{}
	switch tcs := v.(type) {
	case []interface{}:
		for _, tc := range tcs {
			if m, ok := tc.(map[string]interface{}); ok {
				out = append(out, m)
			}
		}
	case []map[string]interface{}:
		out = tcs
	}
	return out
}

func contentBlocksOf(v interface{}) []map[string]interface{} {
	var out []map[string]interface{}
	switch blocks := v.(type) {
	case []interface{}:
		for _, b := range blocks {
			if m, ok := b.(map[string]interface{}); ok {
				out = append(out, m)
			}
		}
	case []map[string]interface{}:
		out = blocks
	}
	return out
}

func contentAsText(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	var parts []string
	for _, b := range contentBlocksOf(v) {
		if t, ok := b["text"].(string); ok {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}

func convertInputContent(v interface{}) interface{} {
	if s, ok := v.(string); ok {
		return s
	}
	var parts []map[string]interface{}
	for _, b := range contentBlocksOf(v) {
		switch b["type"] {
		case "text":
			parts = append(parts, map[string]interface{}{"type": "input_text", "text": b["text"]})
		case "image_url":
			url := ""
			if iu, ok := b["image_url"].(map[string]interface{}); ok {
				url, _ = iu["url"].(string)
			}
			parts = append(parts, map[string]interface{}{"type": "input_image", "image_url": url})
		}
	}
	if parts == nil {
		return ""
	}
	return parts
}

func parseResponsesOutput(raw map[string]interface{}) *ChatResponse {
	cr := &ChatResponse{Type: "chat"}
	cr.ID, _ = raw["id"].(string)
	if u, ok := raw["usage"].(map[string]interface{}); ok {
		cr.Usage = &ChatUsage{}
		if v, ok := u["input_tokens"].(float64); ok {
			cr.Usage.InputTokens = int(v)
		}
		if v, ok := u["output_tokens"].(float64); ok {
			cr.Usage.OutputTokens = int(v)
		}
	}
	output, _ := raw["output"].([]interface{})
	var thinking, text []string
	var toolBlocks []message.ContentBlock
	for _, it := range output {
		item, ok := it.(map[string]interface{})
		if !ok {
			continue
		}
		switch item["type"] {
		case "reasoning":
			for _, s := range contentBlocksOf(item["summary"]) {
				if t, ok := s["text"].(string); ok {
					thinking = append(thinking, t)
				}
			}
		case "message":
			for _, c := range contentBlocksOf(item["content"]) {
				if c["type"] == "output_text" {
					if t, ok := c["text"].(string); ok {
						text = append(text, t)
					}
				}
			}
		case "function_call":
			callID, _ := item["call_id"].(string)
			name, _ := item["name"].(string)
			argsStr, _ := item["arguments"].(string)
			var input interface{}
			if argsStr != "" {
				_ = json.Unmarshal([]byte(argsStr), &input)
			}
			if input == nil {
				input = map[string]interface{}{}
			}
			toolBlocks = append(toolBlocks, message.NewToolUseBlock(callID, name, input))
		}
	}
	if len(thinking) > 0 {
		cr.Content = append(cr.Content, message.NewThinkingBlock(strings.Join(thinking, "\n")))
	}
	if len(text) > 0 {
		cr.Content = append(cr.Content, message.NewTextBlock(strings.Join(text, "")))
	}
	cr.Content = append(cr.Content, toolBlocks...)
	return cr
}

func consumeResponsesStream(body io.ReadCloser, ch chan<- ChatResponse) {
	defer close(ch)
	defer func() { _ = body.Close() }()

	var text, thinking strings.Builder
	toolCalls := map[int]map[string]interface{}{}
	var responseID string

	emit := func() {
		idx := make([]int, 0, len(toolCalls))
		for i := range toolCalls {
			idx = append(idx, i)
		}
		sort.Ints(idx)
		list := make([]map[string]interface{}, 0, len(idx))
		for _, i := range idx {
			list = append(list, toolCalls[i])
		}
		if cr := BuildStreamResponse(responseID, text.String(), thinking.String(), list, nil, nil, nil); cr != nil {
			cr.ID = utils.ShortUUID()
			ch <- *cr
		}
	}

	for event := range ParseSSEStream(body) {
		if event.Data == "" || event.Data == "[DONE]" {
			continue
		}
		var ev map[string]interface{}
		if err := json.Unmarshal([]byte(event.Data), &ev); err != nil {
			continue
		}
		outputIndex := 0
		if v, ok := ev["output_index"].(float64); ok {
			outputIndex = int(v)
		}
		switch ev["type"] {
		case "response.created":
			if r, ok := ev["response"].(map[string]interface{}); ok {
				responseID, _ = r["id"].(string)
			}
		case "response.output_text.delta":
			d, _ := ev["delta"].(string)
			text.WriteString(d)
			emit()
		case "response.reasoning_summary_text.delta":
			d, _ := ev["delta"].(string)
			thinking.WriteString(d)
			emit()
		case "response.output_item.added":
			item, _ := ev["item"].(map[string]interface{})
			if item["type"] == "function_call" {
				callID, _ := item["call_id"].(string)
				name, _ := item["name"].(string)
				args, _ := item["arguments"].(string)
				toolCalls[outputIndex] = map[string]interface{}{"id": callID, "name": name, "input": args}
			}
		case "response.function_call_arguments.delta":
			if tc, ok := toolCalls[outputIndex]; ok {
				d, _ := ev["delta"].(string)
				tc["input"] = tc["input"].(string) + d
				emit()
			}
		case "response.completed", "response.incomplete":
			if r, ok := ev["response"].(map[string]interface{}); ok {
				final := parseResponsesOutput(r)
				if len(final.Content) > 0 || final.Usage != nil {
					ch <- *final
				}
			}
			return
		case "response.failed", "error":
			return
		}
	}
	emit()
}
