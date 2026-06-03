package backend

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/vearne/agentscope-go/internal/utils"
)

const maxExecuteOutput = 100 * 1024 // 100KB

// LocalShellOption configures a LocalShellBackend.
type LocalShellOption func(*LocalShellBackend)

// WithLocalShellID sets a custom sandbox ID.
func WithLocalShellID(id string) LocalShellOption {
	return func(b *LocalShellBackend) { b.sandboxID = id }
}

// WithLocalShellTimeout sets the default command timeout in seconds.
func WithLocalShellTimeout(sec int) LocalShellOption {
	return func(b *LocalShellBackend) { b.defaultTimeout = sec }
}

// WithLocalShellEnv sets environment variables for executed commands.
func WithLocalShellEnv(env []string) LocalShellOption {
	return func(b *LocalShellBackend) { b.env = env }
}

// WithLocalShellWorkingDir sets the working directory for executed commands.
func WithLocalShellWorkingDir(dir string) LocalShellOption {
	return func(b *LocalShellBackend) { b.workingDir = dir }
}

// LocalShellBackend implements SandboxBackend using the host filesystem
// with unrestricted shell execution.
type LocalShellBackend struct {
	rootDir        string
	sandboxID      string
	defaultTimeout int
	env            []string
	workingDir     string
}

func NewLocalShellBackend(rootDir string, opts ...LocalShellOption) *LocalShellBackend {
	b := &LocalShellBackend{
		rootDir:        rootDir,
		sandboxID:      utils.ShortUUID(),
		defaultTimeout: 300,
		env:            os.Environ(),
		workingDir:     rootDir,
	}
	for _, opt := range opts {
		opt(b)
	}
	return b
}

// resolvePath joins path with rootDir and cleans it.
func (b *LocalShellBackend) resolvePath(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(b.rootDir, path)
}

func (b *LocalShellBackend) ID() string { return b.sandboxID }

func (b *LocalShellBackend) LS(ctx context.Context, path string) *LsResult {
	full := b.resolvePath(path)
	entries, err := os.ReadDir(full)
	if err != nil {
		return &LsResult{Error: err.Error()}
	}
	result := &LsResult{Entries: make([]FileInfo, 0, len(entries))}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		result.Entries = append(result.Entries, FileInfo{
			Path:      filepath.Join(path, e.Name()),
			IsDir:     e.IsDir(),
			Size:      info.Size(),
			Modified:  info.ModTime().Format(time.RFC3339),
			Extension: filepath.Ext(e.Name()),
		})
	}
	return result
}

func (b *LocalShellBackend) Read(ctx context.Context, path string, offset, limit int) *ReadResult {
	full := b.resolvePath(path)
	data, err := os.ReadFile(full)
	if err != nil {
		return &ReadResult{Error: err.Error()}
	}
	lines := strings.Split(string(data), "\n")
	if offset < 0 {
		offset = 0
	}
	if offset > len(lines) {
		offset = len(lines)
	}
	end := len(lines)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	content := strings.Join(lines[offset:end], "\n")
	return &ReadResult{FileData: &FileData{Content: content, Encoding: "utf-8"}}
}

func (b *LocalShellBackend) Write(ctx context.Context, path, content string) *WriteResult {
	full := b.resolvePath(path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return &WriteResult{Error: err.Error()}
	}
	_, err := os.Stat(full)
	created := os.IsNotExist(err)
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return &WriteResult{Error: err.Error()}
	}
	return &WriteResult{Path: path, Created: created}
}

func (b *LocalShellBackend) Edit(ctx context.Context, path, oldStr, newStr string, replaceAll bool) *EditResult {
	full := b.resolvePath(path)
	data, err := os.ReadFile(full)
	if err != nil {
		return &EditResult{Error: err.Error()}
	}
	content := string(data)
	count := strings.Count(content, oldStr)
	if count == 0 {
		return &EditResult{Error: fmt.Sprintf("old string not found in %s", path)}
	}
	var replaced string
	if replaceAll {
		replaced = strings.ReplaceAll(content, oldStr, newStr)
	} else {
		replaced = strings.Replace(content, oldStr, newStr, 1)
	}
	if err := os.WriteFile(full, []byte(replaced), 0o644); err != nil {
		return &EditResult{Error: err.Error()}
	}
	return &EditResult{Path: path, Occurrences: count}
}

func (b *LocalShellBackend) Glob(ctx context.Context, pattern, path string) *GlobResult {
	full := b.resolvePath(path)
	matches, err := filepath.Glob(filepath.Join(full, pattern))
	if err != nil {
		return &GlobResult{Error: err.Error()}
	}
	result := &GlobResult{Matches: make([]FileInfo, 0, len(matches))}
	for _, m := range matches {
		info, err := os.Stat(m)
		if err != nil {
			continue
		}
		rel, _ := filepath.Rel(b.rootDir, m)
		result.Matches = append(result.Matches, FileInfo{
			Path:      rel,
			IsDir:     info.IsDir(),
			Size:      info.Size(),
			Modified:  info.ModTime().Format(time.RFC3339),
			Extension: filepath.Ext(m),
		})
	}
	return result
}

func (b *LocalShellBackend) Grep(ctx context.Context, pattern, path, glob string) *GrepResult {
	full := b.resolvePath(path)
	var result GrepResult
	walkFn := func(filePath string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if glob != "" {
			if matched, _ := filepath.Match(glob, d.Name()); !matched {
				return nil
			}
		}
		data, err := os.ReadFile(filePath)
		if err != nil {
			return nil
		}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, pattern) {
				rel, _ := filepath.Rel(b.rootDir, filePath)
				result.Matches = append(result.Matches, GrepMatch{
					Path: rel,
					Line: i + 1,
					Text: line,
				})
			}
		}
		return nil
	}
	if err := filepath.WalkDir(full, walkFn); err != nil {
		return &GrepResult{Error: err.Error()}
	}
	return &result
}

func (b *LocalShellBackend) Execute(ctx context.Context, command string, timeoutSec int) *ExecuteResponse {
	if timeoutSec <= 0 {
		timeoutSec = b.defaultTimeout
	}
	cmdCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, "sh", "-c", command)
	cmd.Env = b.env
	cmd.Dir = b.workingDir

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	output := stdout.String() + stderr.String()
	truncated := false
	if len(output) > maxExecuteOutput {
		output = output[:maxExecuteOutput]
		truncated = true
	}
	resp := &ExecuteResponse{
		Output:    output,
		Truncated: truncated,
	}
	if err != nil {
		if cmdCtx.Err() == context.DeadlineExceeded {
			resp.Output += "\n[command timed out]"
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			code := exitErr.ExitCode()
			resp.ExitCode = &code
		}
		return resp
	}
	code := 0
	resp.ExitCode = &code
	return resp
}

func (b *LocalShellBackend) UploadFiles(ctx context.Context, files []FileUpload) []FileUploadResult {
	results := make([]FileUploadResult, len(files))
	for i, f := range files {
		full := b.resolvePath(f.Path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			results[i] = FileUploadResult{Path: f.Path, Error: ErrPermissionDenied}
			continue
		}
		if err := os.WriteFile(full, f.Data, 0o644); err != nil {
			results[i] = FileUploadResult{Path: f.Path, Error: ErrPermissionDenied}
			continue
		}
		results[i] = FileUploadResult{Path: f.Path}
	}
	return results
}

func (b *LocalShellBackend) DownloadFiles(ctx context.Context, paths []string) []FileDownloadResult {
	results := make([]FileDownloadResult, len(paths))
	for i, p := range paths {
		full := b.resolvePath(p)
		data, err := os.ReadFile(full)
		if err != nil {
			results[i] = FileDownloadResult{Path: p, Error: err.Error()}
			continue
		}
		results[i] = FileDownloadResult{Path: p, Content: data}
	}
	return results
}

// Verify interface compliance.
var _ SandboxBackend = (*LocalShellBackend)(nil)
