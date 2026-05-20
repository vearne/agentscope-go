# 流式输出示例

本目录包含 AgentScope-Go 流式输出功能的完整示例。流式输出允许您在 AI 模型生成响应时实时接收和显示内容，提供更好的用户体验。

## 📚 示例列表

### 1. agent_stream - 基础流式输出
**文件**: `examples/agent_stream/main.go`

演示 ReActAgent 和 DeepAgent 的基本流式输出功能。

**特性**:
- ReActAgent 流式响应
- DeepAgent 流式响应
- 实时打印 token

**运行**:
```bash
export OPENAI_API_KEY="your-api-key"
go run examples/agent_stream/main.go
```

---

### 2. stream_with_tools - 工具调用 + 流式输出
**文件**: `examples/stream_with_tools/main.go`

展示如何在使用工具（天气查询、时间查询）的同时实现流式输出。

**特性**:
- 注册自定义工具
- 工具调用期间的流式响应
- 多个工具调用场景

**运行**:
```bash
export OPENAI_API_KEY="your-api-key"
go run examples/stream_with_tools/main.go
```

---

### 3. stream_comparison - 流式 vs 非流式对比
**文件**: `examples/stream_comparison/main.go`

直观对比流式和非流式响应的用户体验差异。

**特性**:
- 并排对比两种模式
- 性能指标展示
- 首个 token 到达时间比较

**运行**:
```bash
export OPENAI_API_KEY="your-api-key"
go run examples/stream_comparison/main.go
```

---

### 4. interactive_stream - 交互式聊天
**文件**: `examples/interactive_stream/main.go`

一个完整的交互式聊天应用，展示如何在实际对话中使用流式输出。

**特性**:
- 实时对话界面
- 彩色输出
- 会话历史管理
- 命令支持（clear、quit）

**运行**:
```bash
export OPENAI_API_KEY="your-api-key"
go run examples/interactive_stream/main.go
```

**交互命令**:
- `clear` - 清除对话历史
- `quit` 或 `exit` - 退出程序

---

### 5. deep_agent_stream - DeepAgent 高级特性
**文件**: `examples/deep_agent_stream/main.go`

展示 DeepAgent 的高级功能与流式输出的结合。

**特性**:
- 上下文压缩（Context Compression）
- 工具集成
- 长对话管理
- 内存状态监控

**运行**:
```bash
export OPENAI_API_KEY="your-api-key"
go run examples/deep_agent_stream/main.go
```

---

## 🚀 快速开始

### 前置要求
- Go 1.25+
- OpenAI API Key

### 设置环境变量
```bash
export OPENAI_API_KEY="sk-your-api-key-here"
```

### 运行任意示例
```bash
cd examples/<example_name>
go run main.go
```

---

## 💡 核心概念

### 流式 vs 非流式

**非流式模式** (`stream=false`):
```go
m := model.NewOpenAIChatModel("gpt-4o-mini", apiKey, "", false)
resp, err := agent.Reply(ctx, msg)  // 阻塞直到完成
fmt.Println(resp.GetTextContent())   // 一次性打印全部内容
```

**流式模式** (`stream=true`):
```go
m := model.NewOpenAIChatModel("gpt-4o-mini", apiKey, "", true)
ch, err := agent.ReplyStream(ctx, msg)  // 立即返回 channel

// 逐步接收和显示内容
var lastText string
for streamMsg := range ch {
    text := streamMsg.GetTextContent()
    if text != "" && text != lastText {
        fmt.Print(text[len(lastText):])  // 只打印增量
        lastText = text
    }
}
```

---

## 🎯 使用场景

| 场景 | 推荐模式 | 原因 |
|-----|---------|-----|
| 命令行工具 | 流式 | 更好的用户体验，即时反馈 |
| Web API | 流式 | SSE 支持，实时更新前端 |
| 批处理 | 非流式 | 简单，无需处理增量 |
| 长文本生成 | 流式 | 避免用户长时间等待 |
| 快速问答 | 任意 | 响应较短，差异不明显 |

---

## 📊 性能对比

### 首个 Token 到达时间
- **非流式**: 需要等待完整响应（3-10秒）
- **流式**: 通常 0.5-1 秒内开始显示

### 总体完成时间
两种模式的总时间相近，但流式提供更好的用户体验。

---

## 🔧 高级配置

### ReActAgent 选项
```go
agent.NewReActAgent(
    agent.WithReActName("assistant"),
    agent.WithReActModel(model),
    agent.WithReActFormatter(formatter),
    agent.WithReActToolkit(toolkit),
    agent.WithReActSystemPrompt("Custom system prompt"),
    agent.WithReActMaxIters(10),
)
```

### DeepAgent 选项
```go
agent.NewDeepAgent(
    agent.WithDeepName("deep_assistant"),
    agent.WithDeepModel(model),
    agent.WithDeepFormatter(formatter),
    agent.WithDeepToolkit(toolkit),
    agent.WithDeepSystemPrompt("Custom system prompt"),
    agent.WithDeepMaxContextTokens(8000),
    agent.WithDeepCompressor(&agent.TruncatingCompressor{}),
    agent.WithDeepOffloadDir("./offload"),
    agent.WithDeepOffloadThreshold(1000),
)
```

---

## 🐛 常见问题

### Q: 流式输出时如何处理错误？
A: 错误会导致 channel 提前关闭。建议检查 channel 关闭前的最后一条消息的 metadata。

### Q: 可以中途取消流式响应吗？
A: 可以，使用 context 的 Cancel 功能：
```go
ctx, cancel := context.WithCancel(context.Background())
ch, _ := agent.ReplyStream(ctx, msg)

// 在其他 goroutine 中取消
cancel()
```

### Q: 流式模式支持工具调用吗？
A: 完全支持！参见 `stream_with_tools` 示例。

---

## 📖 相关文档

- [API 文档](../../README.md)
- [模型配置](../model_config/main.go)
- [工具使用](../tool_usage/main.go)
- [ReActAgent 文档](../../pkg/agent/react.go)
- [DeepAgent 文档](../../pkg/agent/deep.go)

---

## 🤝 贡献

欢迎提交新的示例或改进现有示例！

## 📄 许可证

与主项目相同
