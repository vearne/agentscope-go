package model

import "strings"

// Provider identifies an OpenAI-compatible chat API. All of them are used with
// formatter.NewOpenAIChatFormatter().
type Provider string

const (
	ProviderOpenAI     Provider = "openai"
	ProviderDeepSeek   Provider = "deepseek"
	ProviderDashScope  Provider = "dashscope"
	ProviderMoonshot   Provider = "moonshot"
	ProviderZhipu      Provider = "zhipu"
	ProviderMiniMax    Provider = "minimax"
	ProviderVolcengine Provider = "volcengine"
	ProviderXAI        Provider = "xai"
	ProviderOllama     Provider = "ollama"
)

var providerBaseURLs = map[Provider]string{
	ProviderOpenAI:     "https://api.openai.com/v1",
	ProviderDeepSeek:   "https://api.deepseek.com/v1",
	ProviderDashScope:  "https://dashscope.aliyuncs.com/compatible-mode/v1",
	ProviderMoonshot:   "https://api.moonshot.cn/v1",
	ProviderZhipu:      "https://open.bigmodel.cn/api/paas/v4",
	ProviderMiniMax:    "https://api.minimaxi.com/v1",
	ProviderVolcengine: "https://ark.cn-beijing.volces.com/api/v3",
	ProviderXAI:        "https://api.x.ai/v1",
	ProviderOllama:     "http://localhost:11434/v1",
}

// ProviderBaseURL returns the default OpenAI-compatible endpoint of p, or "" if unknown.
func ProviderBaseURL(p Provider) string {
	return providerBaseURLs[p]
}

// WithBaseURL overrides the endpoint, e.g. an international region, a proxy or
// a remote Ollama host.
func WithBaseURL(baseURL string) OpenAIModelOption {
	return func(m *OpenAIChatModel) {
		if baseURL != "" {
			m.baseURL = strings.TrimRight(baseURL, "/")
		}
	}
}

// NewProviderChatModel creates a chat model for an OpenAI-compatible provider
// using its default endpoint (overridable with WithBaseURL).
func NewProviderChatModel(p Provider, modelName, apiKey string, stream bool, opts ...OpenAIModelOption) *OpenAIChatModel {
	if p == ProviderOllama && apiKey == "" {
		apiKey = "ollama"
	}
	return NewOpenAIChatModel(modelName, apiKey, ProviderBaseURL(p), stream, opts...)
}

// NewDeepSeekChatModel creates a DeepSeek model (e.g. "deepseek-chat", "deepseek-reasoner").
// Reasoning content is returned as thinking blocks.
func NewDeepSeekChatModel(modelName, apiKey string, stream bool, opts ...OpenAIModelOption) *OpenAIChatModel {
	return NewProviderChatModel(ProviderDeepSeek, modelName, apiKey, stream, opts...)
}

// NewDashScopeChatModel creates an Alibaba Cloud DashScope (Qwen) model, e.g. "qwen-plus".
func NewDashScopeChatModel(modelName, apiKey string, stream bool, opts ...OpenAIModelOption) *OpenAIChatModel {
	return NewProviderChatModel(ProviderDashScope, modelName, apiKey, stream, opts...)
}

// NewMoonshotChatModel creates a Moonshot (Kimi) model, e.g. "kimi-k2-0905-preview".
func NewMoonshotChatModel(modelName, apiKey string, stream bool, opts ...OpenAIModelOption) *OpenAIChatModel {
	return NewProviderChatModel(ProviderMoonshot, modelName, apiKey, stream, opts...)
}

// NewZhipuChatModel creates a Zhipu (GLM) model, e.g. "glm-4.6".
func NewZhipuChatModel(modelName, apiKey string, stream bool, opts ...OpenAIModelOption) *OpenAIChatModel {
	return NewProviderChatModel(ProviderZhipu, modelName, apiKey, stream, opts...)
}

// NewMiniMaxChatModel creates a MiniMax model, e.g. "MiniMax-M2". Use
// WithBaseURL("https://api.minimax.io/v1") for the international endpoint.
func NewMiniMaxChatModel(modelName, apiKey string, stream bool, opts ...OpenAIModelOption) *OpenAIChatModel {
	return NewProviderChatModel(ProviderMiniMax, modelName, apiKey, stream, opts...)
}

// NewVolcengineChatModel creates a Volcengine Ark (Doubao) model; modelName may be a model ID or endpoint ID.
func NewVolcengineChatModel(modelName, apiKey string, stream bool, opts ...OpenAIModelOption) *OpenAIChatModel {
	return NewProviderChatModel(ProviderVolcengine, modelName, apiKey, stream, opts...)
}

// NewXAIChatModel creates an xAI (Grok) model, e.g. "grok-4".
func NewXAIChatModel(modelName, apiKey string, stream bool, opts ...OpenAIModelOption) *OpenAIChatModel {
	return NewProviderChatModel(ProviderXAI, modelName, apiKey, stream, opts...)
}

// NewOllamaChatModel creates a model served by a local Ollama (default
// http://localhost:11434/v1; override with WithBaseURL).
func NewOllamaChatModel(modelName string, stream bool, opts ...OpenAIModelOption) *OpenAIChatModel {
	return NewProviderChatModel(ProviderOllama, modelName, "", stream, opts...)
}
