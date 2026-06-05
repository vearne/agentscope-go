# Backend 示例

本示例演示 `pkg/backend` 包提供的可插拔虚拟文件系统抽象，以及如何通过 `Toolkit` 将文件/命令操作暴露为 Agent 工具。

设计灵感来自 [LangChain Deep Agents](https://github.com/langchain-ai/deepagents) 的 backend 协议：所有操作返回结构化结果，错误以 **in-band** 方式写在结果字段中（而非 Go error），便于 LLM 解析。

## 快速运行

无需 API Key：

```bash
go run ./examples/backend
```

## 接口层次

| 接口 | 能力 | 典型用途 |
|------|------|----------|
| `Backend` | 虚拟文件系统：`LS`、`Read`、`Write`、`Edit`、`Glob`、`Grep` | 让 Agent 读写/搜索文件 |
| `SandboxBackend` | 在 `Backend` 基础上增加 `Execute`、`UploadFiles`、`DownloadFiles` | 代码解释器、沙箱命令执行 |

```text
Backend
  ├── MemoryBackend        进程内 map，无磁盘副作用
  ├── FilesystemBackend    本地磁盘，限制在 root 目录内
  └── CompositeBackend     按路径前缀路由到不同 Backend

SandboxBackend
  └── LocalShellBackend    主机文件系统 + shell 执行
```

## 四种实现

### 1. MemoryBackend — 内存虚拟文件系统

```go
mem := backend.NewMemoryBackend()
mem.Write(ctx, "/hello.txt", "Hello!\n")
result := mem.Read(ctx, "/hello.txt", 0, 0)
```

**特点：**

- 数据存储在进程内 `map[string]*memFile`，目录由路径隐式推导，不单独存节点
- 路径统一规范化为以 `/` 开头的虚拟路径（如 `/src/main.go`）
- `Write` 在文件已存在时返回 `already_exists`（不覆盖）
- `Glob` 支持 `*` 和 `**`；`Grep` 为字面量搜索（非正则）
- 线程安全（`sync.RWMutex`）

**适用场景：** 单元测试、临时草稿区、无需持久化的 Agent 工作区。

### 2. FilesystemBackend — 受限本地磁盘

```go
fs := backend.NewFilesystemBackend(".")
ls := fs.LS(ctx, "/")
```

**特点：**

- 所有路径相对于 `rootDir` 解析，自动拒绝 `..` 等路径穿越
- `rootDir` 不存在时自动创建
- 默认 `Write` 不覆盖已有文件；可通过 `WithFilesystemAllowOverwrite(true)` 开启覆盖
- `Glob`/`Grep` 在真实文件系统上遍历

**适用场景：** 让 Agent 在指定项目目录内安全地读写文件，防止越权访问。

### 3. LocalShellBackend — 主机沙箱

```go
shell := backend.NewLocalShellBackend(".",
    backend.WithLocalShellTimeout(60),
    backend.WithLocalShellWorkingDir("/tmp/workspace"),
)
exec := shell.Execute(ctx, "echo hello", 10)
```

**特点：**

- 实现 `SandboxBackend` 接口，除文件操作外还支持 shell 命令执行
- 通过 `sh -c` 执行命令，默认超时 300 秒，输出上限 100KB
- 支持 `WithLocalShellID`、`WithLocalShellEnv`、`WithLocalShellWorkingDir` 等配置
- 提供 `UploadFiles` / `DownloadFiles` 在主机与后端之间传输文件
- **无路径穿越防护**（与 `FilesystemBackend` 不同），在生产环境需谨慎使用

**适用场景：** 本地开发、CI 脚本、需要 `run_command` 工具的 Agent。

### 4. CompositeBackend — 路径路由组合

```go
comp := backend.NewCompositeBackend(mem).Mount("/workspace", fs)
comp.Write(ctx, "/workspace/notes.txt", "Workspace notes\n")  // → FilesystemBackend
comp.Write(ctx, "/scratch/tmp.txt", "Scratch data\n")           // → MemoryBackend（fallback）
```

**特点：**

- 按路径前缀做最长匹配路由；未匹配的路径交给 `fallback` backend
- 前缀边界检查：`/workspace` 匹配 `/workspace/foo`，但不匹配 `/workspace2/foo`
- 链式 `Mount` 可挂载多个子 backend

**适用场景：** 将持久化工作区（磁盘）与临时草稿区（内存）组合在同一虚拟命名空间下。

## 与 Agent / Toolkit 集成

### 手动使用 Toolkit

```go
tk := tool.NewToolkit()
tk.SetBackend(shell)                        // 必须先设置 backend
_ = tool.RegisterBackendTools(tk)           // 注册文件/搜索工具

// Backend 工具（始终注册）：
//   read_file, write_file, edit_file,
//   list_directory, search_files, search_content

// SandboxBackend 额外注册：
//   run_command
```

### 通过 Agent Option 一键接入

ReActAgent 和 DeepAgent 提供 functional option，会自动 `SetBackend` 并注册工具：

```go
agent.NewReActAgent(
    agent.WithReActBackend(backend.NewLocalShellBackend(".")),
    // ...
)

agent.NewDeepAgent(
    agent.WithDeepBackend(backend.NewFilesystemBackend("./workspace")),
    // ...
)
```

## 错误处理约定

所有 backend 方法返回带 `Error` 字段的结构体，常见错误码：

| 错误码 | 含义 |
|--------|------|
| `file_not_found` | 路径不存在 |
| `permission_denied` | 权限不足或路径越界 |
| `is_directory` | 对目录执行了文件操作 |
| `invalid_path` | 路径格式非法 |
| `already_exists` | 写入时文件已存在 |

Toolkit 层会将 backend 的 `Error` 转为 `ToolResponse{IsError: true}` 返回给 Agent。

## 选型建议

| 需求 | 推荐 Backend |
|------|-------------|
| 测试 / 无副作用 | `MemoryBackend` |
| 安全地操作项目目录 | `FilesystemBackend` |
| Agent 需要跑 shell 命令 | `LocalShellBackend` |
| 磁盘工作区 + 内存草稿 | `CompositeBackend` |

## 相关源码

- 接口与结果类型：`pkg/backend/backend.go`
- 四种实现：`pkg/backend/{memory,filesystem,local_shell,composite}.go`
- Agent 工具注册：`pkg/tool/backend_tools.go`
- 本示例：`examples/backend/main.go`
