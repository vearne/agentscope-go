package model

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/vearne/agentscope-go/pkg/message"
)

func TestProviderChatModels(t *testing.T) {
	cases := []struct {
		m    *OpenAIChatModel
		want string
	}{
		{NewDeepSeekChatModel("deepseek-chat", "k", false), "https://api.deepseek.com/v1"},
		{NewDashScopeChatModel("qwen-plus", "k", false), "https://dashscope.aliyuncs.com/compatible-mode/v1"},
		{NewMoonshotChatModel("kimi", "k", false), "https://api.moonshot.cn/v1"},
		{NewZhipuChatModel("glm-4.6", "k", false), "https://open.bigmodel.cn/api/paas/v4"},
		{NewMiniMaxChatModel("MiniMax-M2", "k", false), "https://api.minimaxi.com/v1"},
		{NewVolcengineChatModel("doubao", "k", false), "https://ark.cn-beijing.volces.com/api/v3"},
		{NewXAIChatModel("grok-4", "k", false), "https://api.x.ai/v1"},
		{NewOllamaChatModel("qwen3", false), "http://localhost:11434/v1"},
		{NewMiniMaxChatModel("MiniMax-M2", "k", false, WithBaseURL("https://api.minimax.io/v1/")), "https://api.minimax.io/v1"},
	}
	for _, c := range cases {
		if c.m.baseURL != c.want {
			t.Errorf("%s: baseURL = %q, want %q", c.m.ModelName(), c.m.baseURL, c.want)
		}
	}
	if NewOllamaChatModel("qwen3", false).apiKey == "" {
		t.Error("ollama should use a placeholder api key")
	}
	if ProviderBaseURL("unknown") != "" {
		t.Error("unknown provider should have empty base URL")
	}
}

func TestOpenAIResponseModel_Call(t *testing.T) {
	var body map[string]interface{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write([]byte(`{
			"id": "resp_1",
			"output": [
				{"type": "reasoning", "summary": [{"type": "summary_text", "text": "think"}]},
				{"type": "message", "content": [{"type": "output_text", "text": "hello"}]},
				{"type": "function_call", "call_id": "call_1", "name": "search", "arguments": "{\"q\":\"go\"}"}
			],
			"usage": {"input_tokens": 12, "output_tokens": 7}
		}`))
	}))
	defer ts.Close()

	m := NewOpenAIResponseModel("gpt-5", "k", ts.URL+"/v1", false, WithReasoning("low", "auto"), WithResponseMaxOutputTokens(100))
	msgs := []FormattedMessage{
		{"role": "system", "content": []interface{}{map[string]interface{}{"type": "text", "text": "sys"}}},
		{"role": "user", "name": "u", "content": []interface{}{
			map[string]interface{}{"type": "text", "text": "hi"},
			map[string]interface{}{"type": "image_url", "image_url": map[string]interface{}{"url": "http://x/img.png"}},
		}},
		{"role": "assistant", "tool_calls": []interface{}{map[string]interface{}{
			"id": "call_0", "type": "function", "function": map[string]interface{}{"name": "search", "arguments": "{}"},
		}}},
		{"role": "tool", "tool_call_id": "call_0", "content": "result"},
	}
	resp, err := m.Call(context.Background(), msgs, CallOption{
		Tools:      []ToolSchema{{Type: "function", Function: FuncSchema{Name: "search", Parameters: map[string]interface{}{"type": "object"}}}},
		ToolChoice: "search",
	})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}

	if len(resp.Content) != 3 || !message.IsThinkingBlock(resp.Content[0]) || resp.GetTextContent() != "hello" {
		t.Fatalf("unexpected content: %#v", resp.Content)
	}
	tu := resp.GetToolUseBlocks()[0]
	if message.GetBlockToolUseID(tu) != "call_1" || message.GetBlockToolUseInput(tu).(map[string]interface{})["q"] != "go" {
		t.Fatalf("unexpected tool use: %v", tu)
	}
	if resp.Usage.InputTokens != 12 || resp.Usage.OutputTokens != 7 {
		t.Fatalf("usage: %+v", resp.Usage)
	}

	input := body["input"].([]interface{})
	if len(input) != 4 {
		t.Fatalf("expected 4 input items, got %d: %v", len(input), input)
	}
	user := input[1].(map[string]interface{})
	parts := user["content"].([]interface{})
	if parts[0].(map[string]interface{})["type"] != "input_text" || parts[1].(map[string]interface{})["type"] != "input_image" {
		t.Fatalf("user content not converted: %v", user)
	}
	if input[2].(map[string]interface{})["type"] != "function_call" || input[3].(map[string]interface{})["type"] != "function_call_output" {
		t.Fatalf("tool items not converted: %v", input)
	}
	tools := body["tools"].([]interface{})
	if tools[0].(map[string]interface{})["name"] != "search" {
		t.Fatalf("tools not flattened: %v", tools)
	}
	if tc := body["tool_choice"].(map[string]interface{}); tc["name"] != "search" {
		t.Fatalf("tool_choice: %v", body["tool_choice"])
	}
	if body["max_output_tokens"].(float64) != 100 || body["reasoning"].(map[string]interface{})["effort"] != "low" {
		t.Fatalf("params missing: %v", body)
	}
}

func TestOpenAIResponseModel_Stream(t *testing.T) {
	events := []string{
		`{"type":"response.created","response":{"id":"resp_1"}}`,
		`{"type":"response.output_text.delta","output_index":0,"delta":"Hel"}`,
		`{"type":"response.output_text.delta","output_index":0,"delta":"lo"}`,
		`{"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","call_id":"c1","name":"search","arguments":""}}`,
		`{"type":"response.function_call_arguments.delta","output_index":1,"delta":"{\"q\":"}`,
		`{"type":"response.function_call_arguments.delta","output_index":1,"delta":"\"go\"}"}`,
		`{"type":"response.completed","response":{"id":"resp_1","output":[` +
			`{"type":"message","content":[{"type":"output_text","text":"Hello"}]},` +
			`{"type":"function_call","call_id":"c1","name":"search","arguments":"{\"q\":\"go\"}"}],` +
			`"usage":{"input_tokens":3,"output_tokens":4}}}`,
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range events {
			_, _ = fmt.Fprintf(w, "event: x\ndata: %s\n\n", e)
		}
	}))
	defer ts.Close()

	ch, err := NewOpenAIResponseModel("gpt-5", "k", ts.URL, true).Stream(context.Background(), []FormattedMessage{{"role": "user", "content": "hi"}})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	var chunks []ChatResponse
	for c := range ch {
		chunks = append(chunks, c)
	}
	if len(chunks) < 3 {
		t.Fatalf("expected incremental chunks, got %d", len(chunks))
	}
	if chunks[0].GetTextContent() != "Hel" {
		t.Fatalf("first delta: %q", chunks[0].GetTextContent())
	}
	final := chunks[len(chunks)-1]
	if final.GetTextContent() != "Hello" || !final.HasToolUse() || final.Usage == nil || final.Usage.OutputTokens != 4 {
		t.Fatalf("unexpected final chunk: %+v", final)
	}
}

func TestOpenAIResponseModel_APIError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad key", http.StatusUnauthorized)
	}))
	defer ts.Close()
	if _, err := NewOpenAIResponseModel("gpt-5", "k", ts.URL, false).Call(context.Background(), nil); err == nil {
		t.Fatal("expected error")
	}
}
