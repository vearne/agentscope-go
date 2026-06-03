// Package backend provides a pluggable abstraction for filesystem operations
// and optional sandboxed code execution, inspired by LangChain Deep Agents'
// backend protocol.
//
// Two interface levels exist:
//
//   - Backend: virtual filesystem (ls, read, write, edit, glob, grep)
//   - SandboxBackend: extends Backend with shell execution and file transfer
//
// Concrete implementations include MemoryBackend (in-process map),
// FilesystemBackend (local disk with root directory), LocalShellBackend
// (host filesystem + shell), and CompositeBackend (path-based routing).
package backend

import "context"

// ---------------------------------------------------------------------------
// Result types — designed for LLM consumption; errors are returned in-band
// rather than raised as panics/Go errors, matching the Deep Agents convention.
// ---------------------------------------------------------------------------

// FileInfo describes a single file or directory entry.
type FileInfo struct {
	Path      string `json:"path"`
	IsDir     bool   `json:"is_dir,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Modified  string `json:"modified,omitempty"`  // ISO 8601
	Extension string `json:"extension,omitempty"` // e.g. ".go", ".txt"
}

// FileData holds file content with encoding metadata.
type FileData struct {
	Content  string `json:"content"`  // UTF-8 text or base64-encoded binary
	Encoding string `json:"encoding"` // "utf-8" or "base64"
}

// FileOpError is a standardised error code returned in result structs.
type FileOpError string

const (
	ErrFileNotFound     FileOpError = "file_not_found"
	ErrPermissionDenied FileOpError = "permission_denied"
	ErrIsDirectory      FileOpError = "is_directory"
	ErrInvalidPath      FileOpError = "invalid_path"
	ErrAlreadyExists    FileOpError = "already_exists"
)

func (e FileOpError) String() string { return string(e) }

// LsResult is the return value of Backend.LS.
type LsResult struct {
	Error   string     `json:"error,omitempty"`
	Entries []FileInfo `json:"entries,omitempty"`
}

// ReadResult is the return value of Backend.Read.
type ReadResult struct {
	Error    string    `json:"error,omitempty"`
	FileData *FileData `json:"file_data,omitempty"`
}

// WriteResult is the return value of Backend.Write.
type WriteResult struct {
	Error   string `json:"error,omitempty"`
	Path    string `json:"path,omitempty"`
	Created bool   `json:"created,omitempty"` // true if the file was newly created
}

// EditResult is the return value of Backend.Edit.
type EditResult struct {
	Error       string `json:"error,omitempty"`
	Path        string `json:"path,omitempty"`
	Occurrences int    `json:"occurrences,omitempty"`
}

// GlobResult is the return value of Backend.Glob.
type GlobResult struct {
	Error   string     `json:"error,omitempty"`
	Matches []FileInfo `json:"matches,omitempty"`
}

// GrepMatch represents a single grep hit.
type GrepMatch struct {
	Path string `json:"path"`
	Line int    `json:"line"` // 1-indexed
	Text string `json:"text"`
}

// GrepResult is the return value of Backend.Grep.
type GrepResult struct {
	Error   string      `json:"error,omitempty"`
	Matches []GrepMatch `json:"matches,omitempty"`
}

// FileUpload represents a single file to upload into a backend.
type FileUpload struct {
	Path string // destination path inside the backend
	Data []byte // raw file content
}

// FileUploadResult is the per-file result of Backend.UploadFiles.
type FileUploadResult struct {
	Path  string      `json:"path"`
	Error FileOpError `json:"error,omitempty"`
}

// FileDownloadResult is the per-file result of Backend.DownloadFiles.
type FileDownloadResult struct {
	Path    string `json:"path"`
	Content []byte `json:"content,omitempty"`
	Error   string `json:"error,omitempty"`
}

// ExecuteResponse is the return value of SandboxBackend.Execute.
type ExecuteResponse struct {
	Output    string `json:"output"`              // combined stdout + stderr
	ExitCode  *int   `json:"exit_code"`           // nil when the command could not be started
	Truncated bool   `json:"truncated,omitempty"` // true when output was truncated
}

// ---------------------------------------------------------------------------
// Interfaces
// ---------------------------------------------------------------------------

// Backend is the base virtual-filesystem protocol. All methods accept a
// context for cancellation and tracing, and return structured results with
// in-band errors so that LLM consumers always get a parseable response.
type Backend interface {
	// LS lists directory entries at the given path.
	LS(ctx context.Context, path string) *LsResult

	// Read reads file content with optional offset (0-indexed line number) and
	// limit (max lines to return). A limit of 0 means no limit.
	Read(ctx context.Context, path string, offset, limit int) *ReadResult

	// Write creates a new file with the given content. If the file already
	// exists implementations may either error or overwrite (configurable).
	Write(ctx context.Context, path, content string) *WriteResult

	// Edit performs an exact string replacement in an existing file.
	// When replaceAll is false only the first occurrence is replaced.
	Edit(ctx context.Context, path, oldStr, newStr string, replaceAll bool) *EditResult

	// Glob finds files matching a glob pattern under the given directory.
	Glob(ctx context.Context, pattern, path string) *GlobResult

	// Grep performs a literal (non-regex) text search across files.
	// path and glob optionally restrict the search scope.
	Grep(ctx context.Context, pattern, path, glob string) *GrepResult
}

// SandboxBackend extends Backend with shell command execution and file
// transfer capabilities, suitable for code-interpreter sandboxes.
type SandboxBackend interface {
	Backend

	// ID returns a unique identifier for this sandbox instance.
	ID() string

	// Execute runs a shell command inside the sandbox and returns the
	// combined stdout/stderr output.
	Execute(ctx context.Context, command string, timeoutSec int) *ExecuteResponse

	// UploadFiles transfers files from the host into the backend.
	UploadFiles(ctx context.Context, files []FileUpload) []FileUploadResult

	// DownloadFiles transfers files from the backend to the host.
	DownloadFiles(ctx context.Context, paths []string) []FileDownloadResult
}
