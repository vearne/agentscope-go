package tool

import (
	"context"
	"fmt"
	"strings"

	"github.com/vearne/agentscope-go/pkg/backend"
)

// RegisterBackendTools registers all backend-aware tools (read_file, write_file,
// edit_file, list_directory, search_files, search_content, run_command) on the
// toolkit. The toolkit must have a backend set via SetBackend before calling
// this function. If the backend also implements SandboxBackend, run_command is
// registered as well.
func RegisterBackendTools(tk *Toolkit) error {
	b := tk.GetBackend()
	if b == nil {
		return fmt.Errorf("toolkit has no backend set")
	}

	if err := registerReadFile(tk, b); err != nil {
		return err
	}
	if err := registerWriteFile(tk, b); err != nil {
		return err
	}
	if err := registerEditFile(tk, b); err != nil {
		return err
	}
	if err := registerListDirectory(tk, b); err != nil {
		return err
	}
	if err := registerSearchFiles(tk, b); err != nil {
		return err
	}
	if err := registerSearchContent(tk, b); err != nil {
		return err
	}

	if sb, ok := b.(backend.SandboxBackend); ok {
		if err := registerRunCommand(tk, sb); err != nil {
			return err
		}
	}

	return nil
}

func registerReadFile(tk *Toolkit, b backend.Backend) error {
	params := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"file_path": map[string]interface{}{
				"type":        "string",
				"description": "The path of the file to read.",
			},
			"offset": map[string]interface{}{
				"type":        "integer",
				"description": "Line offset (0-indexed) to start reading from.",
			},
			"limit": map[string]interface{}{
				"type":        "integer",
				"description": "Maximum number of lines to return. 0 means no limit.",
			},
		},
		"required": []string{"file_path"},
	}
	return tk.Register("read_file", "Read the contents of a file.", params, makeReadFile(b))
}

func makeReadFile(b backend.Backend) ToolFunc {
	return func(ctx context.Context, args map[string]interface{}) (*ToolResponse, error) {
		path, ok := args["file_path"].(string)
		if !ok {
			return &ToolResponse{Content: "file_path must be a string", IsError: true}, nil
		}
		offset := 0
		if v, ok := args["offset"]; ok {
			offset = toInt(v)
		}
		limit := 0
		if v, ok := args["limit"]; ok {
			limit = toInt(v)
		}

		result := b.Read(ctx, path, offset, limit)
		if result.Error != "" {
			return &ToolResponse{Content: result.Error, IsError: true}, nil
		}
		if result.FileData == nil {
			return &ToolResponse{Content: ""}, nil
		}
		return &ToolResponse{Content: result.FileData.Content}, nil
	}
}

func registerWriteFile(tk *Toolkit, b backend.Backend) error {
	params := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"file_path": map[string]interface{}{
				"type":        "string",
				"description": "The path of the file to write.",
			},
			"content": map[string]interface{}{
				"type":        "string",
				"description": "The content to write to the file.",
			},
		},
		"required": []string{"file_path", "content"},
	}
	return tk.Register("write_file", "Write content to a file, creating it if it does not exist.", params, makeWriteFile(b))
}

func makeWriteFile(b backend.Backend) ToolFunc {
	return func(ctx context.Context, args map[string]interface{}) (*ToolResponse, error) {
		path, ok := args["file_path"].(string)
		if !ok {
			return &ToolResponse{Content: "file_path must be a string", IsError: true}, nil
		}
		content, ok := args["content"].(string)
		if !ok {
			return &ToolResponse{Content: "content must be a string", IsError: true}, nil
		}

		result := b.Write(ctx, path, content)
		if result.Error != "" {
			return &ToolResponse{Content: result.Error, IsError: true}, nil
		}
		verb := "written"
		if result.Created {
			verb = "created"
		}
		return &ToolResponse{Content: fmt.Sprintf("Successfully %s %s", verb, result.Path)}, nil
	}
}

func registerEditFile(tk *Toolkit, b backend.Backend) error {
	params := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"file_path": map[string]interface{}{
				"type":        "string",
				"description": "The path of the file to edit.",
			},
			"old_string": map[string]interface{}{
				"type":        "string",
				"description": "The exact string to find and replace.",
			},
			"new_string": map[string]interface{}{
				"type":        "string",
				"description": "The replacement string.",
			},
			"replace_all": map[string]interface{}{
				"type":        "boolean",
				"description": "Whether to replace all occurrences (default false).",
			},
		},
		"required": []string{"file_path", "old_string", "new_string"},
	}
	return tk.Register("edit_file", "Perform an exact string replacement in a file.", params, makeEditFile(b))
}

func makeEditFile(b backend.Backend) ToolFunc {
	return func(ctx context.Context, args map[string]interface{}) (*ToolResponse, error) {
		path, ok := args["file_path"].(string)
		if !ok {
			return &ToolResponse{Content: "file_path must be a string", IsError: true}, nil
		}
		oldStr, ok := args["old_string"].(string)
		if !ok {
			return &ToolResponse{Content: "old_string must be a string", IsError: true}, nil
		}
		newStr, ok := args["new_string"].(string)
		if !ok {
			return &ToolResponse{Content: "new_string must be a string", IsError: true}, nil
		}
		replaceAll := false
		if v, ok := args["replace_all"].(bool); ok {
			replaceAll = v
		}

		result := b.Edit(ctx, path, oldStr, newStr, replaceAll)
		if result.Error != "" {
			return &ToolResponse{Content: result.Error, IsError: true}, nil
		}
		return &ToolResponse{Content: fmt.Sprintf("Replaced %d occurrence(s) in %s", result.Occurrences, result.Path)}, nil
	}
}

func registerListDirectory(tk *Toolkit, b backend.Backend) error {
	params := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path": map[string]interface{}{
				"type":        "string",
				"description": "The directory path to list.",
			},
		},
		"required": []string{"path"},
	}
	return tk.Register("list_directory", "List files and directories at the given path.", params, makeListDirectory(b))
}

func makeListDirectory(b backend.Backend) ToolFunc {
	return func(ctx context.Context, args map[string]interface{}) (*ToolResponse, error) {
		path, ok := args["path"].(string)
		if !ok {
			return &ToolResponse{Content: "path must be a string", IsError: true}, nil
		}

		result := b.LS(ctx, path)
		if result.Error != "" {
			return &ToolResponse{Content: result.Error, IsError: true}, nil
		}

		var sb strings.Builder
		for _, entry := range result.Entries {
			prefix := "  "
			if entry.IsDir {
				prefix = "D "
			}
			fmt.Fprintf(&sb, "%s%s\n", prefix, entry.Path)
		}
		return &ToolResponse{Content: sb.String()}, nil
	}
}

func registerSearchFiles(tk *Toolkit, b backend.Backend) error {
	params := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"pattern": map[string]interface{}{
				"type":        "string",
				"description": "Glob pattern to match files against.",
			},
			"path": map[string]interface{}{
				"type":        "string",
				"description": "Directory to search in.",
			},
		},
		"required": []string{"pattern"},
	}
	return tk.Register("search_files", "Search for files matching a glob pattern.", params, makeSearchFiles(b))
}

func makeSearchFiles(b backend.Backend) ToolFunc {
	return func(ctx context.Context, args map[string]interface{}) (*ToolResponse, error) {
		pattern, ok := args["pattern"].(string)
		if !ok {
			return &ToolResponse{Content: "pattern must be a string", IsError: true}, nil
		}
		path := ""
		if v, ok := args["path"].(string); ok {
			path = v
		}

		result := b.Glob(ctx, pattern, path)
		if result.Error != "" {
			return &ToolResponse{Content: result.Error, IsError: true}, nil
		}

		var sb strings.Builder
		for _, f := range result.Matches {
			sb.WriteString(f.Path)
			sb.WriteByte('\n')
		}
		return &ToolResponse{Content: sb.String()}, nil
	}
}

func registerSearchContent(tk *Toolkit, b backend.Backend) error {
	params := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"pattern": map[string]interface{}{
				"type":        "string",
				"description": "Text pattern to search for.",
			},
			"path": map[string]interface{}{
				"type":        "string",
				"description": "Directory or file to search in.",
			},
			"glob": map[string]interface{}{
				"type":        "string",
				"description": "File glob filter (e.g. \"*.go\").",
			},
		},
		"required": []string{"pattern"},
	}
	return tk.Register("search_content", "Search for a text pattern in files.", params, makeSearchContent(b))
}

func makeSearchContent(b backend.Backend) ToolFunc {
	return func(ctx context.Context, args map[string]interface{}) (*ToolResponse, error) {
		pattern, ok := args["pattern"].(string)
		if !ok {
			return &ToolResponse{Content: "pattern must be a string", IsError: true}, nil
		}
		path := ""
		if v, ok := args["path"].(string); ok {
			path = v
		}
		glob := ""
		if v, ok := args["glob"].(string); ok {
			glob = v
		}

		result := b.Grep(ctx, pattern, path, glob)
		if result.Error != "" {
			return &ToolResponse{Content: result.Error, IsError: true}, nil
		}

		var sb strings.Builder
		for _, m := range result.Matches {
			fmt.Fprintf(&sb, "%s:%d: %s\n", m.Path, m.Line, m.Text)
		}
		return &ToolResponse{Content: sb.String()}, nil
	}
}

func registerRunCommand(tk *Toolkit, sb backend.SandboxBackend) error {
	params := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"command": map[string]interface{}{
				"type":        "string",
				"description": "The shell command to execute.",
			},
			"timeout": map[string]interface{}{
				"type":        "integer",
				"description": "Timeout in seconds.",
			},
		},
		"required": []string{"command"},
	}
	return tk.Register("run_command", "Execute a shell command in the sandbox.", params, makeRunCommand(sb))
}

func makeRunCommand(sb backend.SandboxBackend) ToolFunc {
	return func(ctx context.Context, args map[string]interface{}) (*ToolResponse, error) {
		command, ok := args["command"].(string)
		if !ok {
			return &ToolResponse{Content: "command must be a string", IsError: true}, nil
		}
		timeout := 0
		if v, ok := args["timeout"]; ok {
			timeout = toInt(v)
		}

		result := sb.Execute(ctx, command, timeout)
		content := result.Output
		if result.ExitCode != nil {
			content += fmt.Sprintf("\n[exit code: %d]", *result.ExitCode)
		}
		if result.Truncated {
			content += "\n[output truncated]"
		}
		return &ToolResponse{Content: content}, nil
	}
}
