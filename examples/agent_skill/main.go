// This example demonstrates the agent skill system:
// 1) registering skills from SKILL.md directories and generating prompts
// 2) injecting GetAgentSkillPrompt() into a ReActAgent system prompt
//
// Part 1 needs no API key. Part 2 runs a live agent when OPENAI_API_KEY is set.
//
// Run from repo root:  go run ./examples/agent_skill
// Or from this dir:    go run .
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/vearne/agentscope-go/pkg/agent"
	"github.com/vearne/agentscope-go/pkg/formatter"
	"github.com/vearne/agentscope-go/pkg/memory"
	"github.com/vearne/agentscope-go/pkg/model"
	"github.com/vearne/agentscope-go/pkg/tool"
)

func main() {
	root := exampleRoot()
	skillDir := func(name string) string {
		return filepath.Join(root, name)
	}

	demoToolkitAPI(skillDir)
	demoWireIntoReActAgent(skillDir)
}

// demoToolkitAPI shows register / prompt / template / remove without calling a model.
func demoToolkitAPI(skillDir func(string) string) {
	tk := tool.NewToolkit()

	fmt.Println("=== Part 1: Toolkit skill API (no model) ===")
	if err := tk.RegisterAgentSkill(skillDir("weather_skill")); err != nil {
		log.Fatalf("register weather_skill: %v", err)
	}
	fmt.Println("  Registered: weather_skill")

	if err := tk.RegisterAgentSkill(skillDir("code_review_skill")); err != nil {
		log.Fatalf("register code_review_skill: %v", err)
	}
	fmt.Println("  Registered: code_review_skill")

	fmt.Println("\n=== Registered Skills ===")
	for _, s := range tk.GetAgentSkills() {
		fmt.Printf("  - %s: %s\n", s.Name, s.Description)
	}

	fmt.Println("\n=== Default Skill Prompt ===")
	prompt := tk.GetAgentSkillPrompt()
	fmt.Println(prompt)

	fmt.Println("\n=== Custom Template Prompt ===")
	customPrompt := tk.GetAgentSkillPromptWithTemplate(
		"# Available Skills\nUse these skills to assist the user.",
		"- **%s**: %s (see %s/SKILL.md)",
	)
	fmt.Println(customPrompt)

	fmt.Println("\n=== Remove 'Weather Query' ===")
	if err := tk.RemoveAgentSkill("Weather Query"); err != nil {
		log.Fatalf("remove skill: %v", err)
	}
	fmt.Println("  Removed.")

	fmt.Println("\n=== Skills After Removal ===")
	for _, s := range tk.GetAgentSkills() {
		fmt.Printf("  - %s: %s\n", s.Name, s.Description)
	}

	fmt.Println("\n=== Remove 'Code Review' ===")
	if err := tk.RemoveAgentSkill("Code Review"); err != nil {
		log.Fatalf("remove skill: %v", err)
	}
	if tk.GetAgentSkillPrompt() == "" {
		fmt.Println("  (prompt is empty after removing all skills)")
	}

	fmt.Println("\n=== RegisterAgentSkillWithTools ===")
	tk2 := tool.NewToolkit()
	if err := tk2.RegisterAgentSkillWithTools(skillDir("weather_skill")); err != nil {
		log.Fatalf("RegisterAgentSkillWithTools: %v", err)
	}
	fmt.Printf("  Skills: %d, Has view_text_file: %v\n",
		len(tk2.GetAgentSkills()), tk2.HasTool("view_text_file"))

	fmt.Println("\n=== Error Handling ===")
	err := tk.RegisterAgentSkill("./nonexistent_dir")
	fmt.Printf("  Missing dir: %v\n", err)

	tmpDir := os.TempDir()
	err = tk.RegisterAgentSkill(tmpDir)
	fmt.Printf("  Missing SKILL.md: %v\n", err)
}

// demoWireIntoReActAgent shows the missing piece: skill catalog goes into the
// agent system prompt; full SKILL.md is loaded later via view_text_file.
func demoWireIntoReActAgent(skillDir func(string) string) {
	fmt.Println("\n=== Part 2: Inject skill prompt into ReActAgent ===")

	tk := tool.NewToolkit()
	// RegisterAgentSkillWithTools also registers view_text_file so the model
	// can read SKILL.md on demand.
	if err := tk.RegisterAgentSkillWithTools(skillDir("weather_skill")); err != nil {
		log.Fatalf("RegisterAgentSkillWithTools: %v", err)
	}
	// weather_skill instructions tell the model to use execute_shell (curl wttr.in).
	if err := tool.RegisterShellTool(tk); err != nil {
		log.Fatalf("RegisterShellTool: %v", err)
	}

	skillPrompt := tk.GetAgentSkillPrompt()
	sysPrompt := "You are a helpful assistant.\n" +
		"When a task matches an available skill, read its SKILL.md with view_text_file first, then follow it.\n\n" +
		skillPrompt

	fmt.Println("--- System prompt passed to WithReActSystemPrompt ---")
	fmt.Println(sysPrompt)
	fmt.Println("--- end system prompt ---")

	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		fmt.Println("\nOPENAI_API_KEY not set; skipping live Reply.")
		fmt.Println("Set OPENAI_API_KEY (optional: OPENAI_MODEL, OPENAI_BASE_URL) to run the agent.")
		return
	}

	modelName := os.Getenv("OPENAI_MODEL")
	if modelName == "" {
		modelName = "gpt-4o"
	}
	baseURL := os.Getenv("OPENAI_BASE_URL")

	m := model.NewOpenAIChatModel(modelName, apiKey, baseURL, false)
	f := formatter.NewOpenAIChatFormatter()
	a := agent.NewReActAgent(
		agent.WithReActName("Friday"),
		agent.WithReActModel(m),
		agent.WithReActFormatter(f),
		agent.WithReActMemory(memory.NewInMemoryMemory()),
		agent.WithReActToolkit(tk),
		agent.WithReActMaxIters(8),
		agent.WithReActSystemPrompt(sysPrompt),
	)

	msg := agent.NewUserMsg("user", "What's the weather like in Beijing? Use the weather skill.")
	resp, err := a.Reply(context.Background(), msg)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("\n[%s] %s\n", resp.Name, resp.GetTextContent())
}

func exampleRoot() string {
	for _, c := range []string{".", "examples/agent_skill"} {
		if _, err := os.Stat(filepath.Join(c, "weather_skill", "SKILL.md")); err == nil {
			return c
		}
	}
	return "."
}
