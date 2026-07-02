// This example demonstrates RubricMiddleware — LLM-as-a-judge self-evaluation
// on DeepAgent. After the agent produces an initial answer, a separate grader
// model checks the transcript against criteria in the rubric. If any criterion
// fails, the grader injects revision feedback and the agent tries again, up to
// max_iterations times.
//
// Run:
//
//	export OPENAI_API_KEY="your-api-key"
//	go run ./examples/rubric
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

func main() {
	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		log.Fatal("Please set OPENAI_API_KEY environment variable")
	}

	ctx := context.Background()

	workerModel := model.NewOpenAIChatModel("gpt-4o-mini", apiKey, "", false)
	graderModel := model.NewOpenAIChatModel("gpt-4o-mini", apiKey, "", false)
	f := formatter.NewOpenAIChatFormatter()

	rubric, err := agent.NewRubricMiddleware(
		agent.WithRubricModel(graderModel),
		agent.WithRubricFormatter(f),
		agent.WithRubricMaxIterations(3),
		agent.WithRubricOnEvaluation(func(ev agent.RubricEvaluation) {
			fmt.Printf("\n--- Grader pass %d: %s ---\n", ev.Iteration+1, ev.Result)
			if ev.Explanation != "" {
				fmt.Println(ev.Explanation)
			}
			for _, c := range ev.Criteria {
				status := "PASS"
				if !c.Passed {
					status = "FAIL"
				}
				fmt.Printf("  [%s] %s", status, c.Name)
				if c.Gap != "" {
					fmt.Printf(" — %s", c.Gap)
				}
				fmt.Println()
			}
		}),
	)
	if err != nil {
		log.Fatal(err)
	}

	deepAg := agent.NewDeepAgent(
		agent.WithDeepName("writer"),
		agent.WithDeepModel(workerModel),
		agent.WithDeepFormatter(f),
		agent.WithDeepRubric(rubric),
		agent.WithDeepSystemPrompt(
			"You are a concise technical writer. Follow the user's task and any "+
				"later revision feedback from the grader."),
		agent.WithDeepMaxIters(5),
	)

	task := "Write a one-paragraph elevator pitch (3-4 sentences) for a note-taking app " +
		"called MemoFlow that syncs across devices."

	rubricText := `- Exactly 3 or 4 sentences
- Mentions the product name "MemoFlow"
- Highlights cross-device sync as a key benefit
- Uses a friendly, non-technical tone (no jargon like "SaaS" or "API")`

	msg := agent.NewUserMsgWithRubric("user", task, rubricText)

	fmt.Println("=== Task ===")
	fmt.Println(task)
	fmt.Println("\n=== Rubric ===")
	fmt.Println(rubricText)
	fmt.Println("\n=== Agent working (grader may request revisions) ===")

	resp, err := deepAg.Reply(ctx, msg)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("\n=== Final Response ===")
	fmt.Printf("[%s] %s\n", resp.Name, resp.GetTextContent())

	state := deepAg.RubricState()
	fmt.Println("\n=== Rubric State ===")
	if state.Status != nil {
		fmt.Printf("Status: %s\n", *state.Status)
	}
	fmt.Printf("Grading passes: %d\n", len(state.Evaluations))
}
