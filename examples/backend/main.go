package main

import (
	"context"
	"fmt"
	"log"

	"github.com/vearne/agentscope-go/pkg/backend"
	"github.com/vearne/agentscope-go/pkg/tool"
)

func main() {
	ctx := context.Background()

	// --- MemoryBackend: in-process virtual filesystem ---
	mem := backend.NewMemoryBackend()

	mem.Write(ctx, "/hello.txt", "Hello from MemoryBackend!\n")
	result := mem.Read(ctx, "/hello.txt", 0, 0)
	fmt.Printf("MemoryBackend read /hello.txt: %s\n", result.FileData.Content)

	mem.Write(ctx, "/src/main.go", "package main\n")
	mem.Write(ctx, "/src/utils.go", "package main\n")
	glob := mem.Glob(ctx, "*.go", "/src")
	fmt.Printf("MemoryBackend glob *.go in /src: %d matches\n", len(glob.Matches))
	grep := mem.Grep(ctx, "package", "", "")
	fmt.Printf("MemoryBackend grep 'package': %d matches\n", len(grep.Matches))

	edit := mem.Edit(ctx, "/hello.txt", "MemoryBackend", "World", false)
	fmt.Printf("MemoryBackend edit: %d occurrences replaced\n", edit.Occurrences)

	// --- FilesystemBackend: local disk with root restriction ---
	fs := backend.NewFilesystemBackend(".")
	ls := fs.LS(ctx, "/")
	fmt.Printf("\nFilesystemBackend LS /: %d entries\n", len(ls.Entries))

	// --- LocalShellBackend: shell execution + filesystem ---
	shell := backend.NewLocalShellBackend(".")
	exec := shell.Execute(ctx, "echo 'Hello from shell!'", 10)
	fmt.Printf("LocalShellBackend execute: exit_code=%v output=%q\n", exec.ExitCode, exec.Output)

	// --- CompositeBackend: path-based routing ---
	comp := backend.NewCompositeBackend(mem).Mount("/workspace", fs)
	comp.Write(ctx, "/workspace/notes.txt", "Workspace notes\n")
	comp.Write(ctx, "/scratch/tmp.txt", "Scratch data\n")
	fmt.Printf("\nCompositeBackend read /workspace/notes.txt: %s\n", comp.Read(ctx, "/workspace/notes.txt", 0, 0).FileData.Content)
	fmt.Printf("CompositeBackend read /scratch/tmp.txt: %s\n", comp.Read(ctx, "/scratch/tmp.txt", 0, 0).FileData.Content)

	// --- Backend-aware tools on a Toolkit ---
	tk := tool.NewToolkit()
	tk.SetBackend(shell)

	if err := tool.RegisterBackendTools(tk); err != nil {
		log.Fatal(err)
	}

	fmt.Println("\n=== Backend Tools Registered ===")
	for _, name := range tk.GetToolNames() {
		fmt.Printf("  - %s\n", name)
	}

	resp, err := tk.Execute(ctx, "run_command", map[string]interface{}{
		"command": "echo 'backend tool works!'",
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("\nrun_command result: %s", resp.Content)

	resp, err = tk.Execute(ctx, "list_directory", map[string]interface{}{
		"path": ".",
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("list_directory result: %s", resp.Content)
}
