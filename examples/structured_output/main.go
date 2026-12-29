// This example asks a ReAct agent for a structured answer. The schema is
// derived from a Go struct (json/description/enum tags) and the agent must
// finish by calling the generate_response tool; the result is decoded into
// the struct.
//
//	export DASHSCOPE_API_KEY=...
//	go run ./examples/structured_output
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/vearne/agentscope-go/pkg/agent"
	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/model"
)

type MovieReview struct {
	Title     string   `json:"title" description:"movie title"`
	Year      int      `json:"year" description:"release year"`
	Sentiment string   `json:"sentiment" enum:"positive,neutral,negative"`
	Score     float64  `json:"score" description:"rating from 0 to 10"`
	Keywords  []string `json:"keywords" description:"3-5 keywords describing the movie"`
}

func main() {
	a := agent.NewReActAgent(
		agent.WithReActName("critic"),
		agent.WithReActModel(model.NewDashScopeChatModel("qwen-plus", os.Getenv("DASHSCOPE_API_KEY"), false)),
		agent.WithReActFormatter(formatter.NewOpenAIChatFormatter()),
		agent.WithReActSystemPrompt("You are a film critic."),
	)

	var review MovieReview
	resp, err := a.ReplyStructured(context.Background(),
		agent.NewUserMsg("user", "Review the movie Interstellar in one paragraph."), &review)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("%+v\n", review)
	fmt.Println("raw:", resp.Metadata[agent.StructuredOutputMetadataKey])
}
