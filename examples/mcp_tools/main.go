// This example connects a ReAct agent to MCP servers: a local stdio server
// (the official filesystem server via npx) and, optionally, a remote
// Streamable HTTP server. Remote tools are registered into the toolkit and
// used like any other tool.
//
//	export DEEPSEEK_API_KEY=...
//	export MCP_HTTP_URL=https://example.com/mcp   # optional
//	go run ./examples/mcp_tools
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/vearne/agentscope-go/pkg/agent"
	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/mcp"
	"github.com/vearne/agentscope-go/pkg/model"
	"github.com/vearne/agentscope-go/pkg/tool"
)

func main() {
	ctx := context.Background()
	tk := tool.NewToolkit()

	dir, _ := os.Getwd()
	fs, err := mcp.NewStdioClient(ctx, "filesystem", mcp.StdioConfig{
		Command: "npx",
		Args:    []string{"-y", "@modelcontextprotocol/server-filesystem", dir},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = fs.Close() }()

	names, err := fs.RegisterTools(ctx, tk, mcp.WithPrefix("fs_"), mcp.WithInclude("list_directory", "read_text_file"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("filesystem tools:", names)

	if url := os.Getenv("MCP_HTTP_URL"); url != "" {
		remote, err := mcp.NewHTTPClient(ctx, "remote", mcp.HTTPConfig{
			URL:     url,
			Headers: map[string]string{"Authorization": "Bearer " + os.Getenv("MCP_HTTP_TOKEN")},
		})
		if err != nil {
			log.Fatal(err)
		}
		defer func() { _ = remote.Close() }()
		remoteNames, err := remote.RegisterTools(ctx, tk, mcp.WithPrefix("remote_"))
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println("remote tools:", remoteNames)
	}

	a := agent.NewReActAgent(
		agent.WithReActName("assistant"),
		agent.WithReActModel(model.NewDeepSeekChatModel("deepseek-chat", os.Getenv("DEEPSEEK_API_KEY"), false)),
		agent.WithReActFormatter(formatter.NewOpenAIChatFormatter()),
		agent.WithReActToolkit(tk),
		agent.WithReActSystemPrompt("You are a helpful assistant. Use the filesystem tools to inspect files."),
	)

	resp, err := a.Reply(ctx, agent.NewUserMsg("user", "List the files in the current directory and summarize README.md."))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(resp.GetTextContent())
}
