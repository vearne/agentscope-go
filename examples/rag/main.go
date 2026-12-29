// This example builds a knowledge base from the repository's markdown files
// and answers questions with retrieval-augmented generation in two ways:
// automatic injection through the RAG middleware, and an explicit
// retrieve_knowledge tool the agent may call.
//
// It runs fully locally with Ollama:
//
//	ollama pull nomic-embed-text && ollama pull qwen3
//	go run ./examples/rag
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/vearne/agentscope-go/pkg/agent"
	"github.com/vearne/agentscope-go/pkg/embedding"
	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/model"
	"github.com/vearne/agentscope-go/pkg/rag"
	"github.com/vearne/agentscope-go/pkg/tool"
)

func main() {
	ctx := context.Background()

	kb := rag.NewKnowledgeBase(
		embedding.NewOllamaEmbedding("nomic-embed-text", ""),
		rag.NewInMemoryVectorStore(),
		rag.WithChunker(rag.NewTextChunker(600, 80)),
		rag.WithScoreThreshold(0.3),
	)

	docs, err := rag.LoadDir("pkg", ".md")
	if err != nil {
		log.Fatal(err)
	}
	n, err := kb.AddDocuments(ctx, docs...)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("indexed %d chunks from %d documents\n", n, len(docs))

	m := model.NewOllamaChatModel("qwen3", false)
	f := formatter.NewOpenAIChatFormatter()

	// 1. Middleware: relevant passages are injected into every request.
	auto := agent.NewReActAgent(
		agent.WithReActName("auto_rag"),
		agent.WithReActModel(m),
		agent.WithReActFormatter(f),
		agent.WithReActMiddleware(rag.NewMiddleware(kb, rag.WithRetrieveLimit(3))),
	)
	resp, err := auto.Reply(ctx, agent.NewUserMsg("user", "Which memory backends are supported?"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("[middleware]", resp.GetTextContent())

	// 2. Tool: the agent decides when to search.
	tk := tool.NewToolkit()
	if err := rag.RegisterRetrieveTool(tk, kb, "", "Search the project documentation.", 3); err != nil {
		log.Fatal(err)
	}
	agentic := agent.NewReActAgent(
		agent.WithReActName("agentic_rag"),
		agent.WithReActModel(m),
		agent.WithReActFormatter(f),
		agent.WithReActToolkit(tk),
	)
	resp, err = agentic.Reply(ctx, agent.NewUserMsg("user", "How does the markdown tiered memory work?"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("[tool]", resp.GetTextContent())
}
