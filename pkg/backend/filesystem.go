package backend

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// FilesystemOption configures a FilesystemBackend.
type FilesystemOption func(*FilesystemBackend)

// WithFilesystemAllowOverwrite sets whether Write overwrites existing files.
func WithFilesystemAllowOverwrite(v bool) FilesystemOption {
	return func(fb *FilesystemBackend) { fb.allowOverwrite = v }
}

// FilesystemBackend implements Backend backed by the local filesystem,
// restricted to a root directory. All paths are resolved relative to rootDir
// and path-traversal attempts are rejected.
type FilesystemBackend struct {
	rootDir        string
	allowOverwrite bool
}

// NewFilesystemBackend creates a FilesystemBackend rooted at rootDir.
// The directory is created if it does not exist.
func NewFilesystemBackend(rootDir string, opts ...FilesystemOption) *FilesystemBackend {
	abs, _ := filepath.Abs(rootDir)
	fb := &FilesystemBackend{rootDir: abs}
	for _, o := range opts {
		o(fb)
	}
	_ = os.MkdirAll(abs, 0755)
	return fb
}

// resolve safely joins path with rootDir, rejecting traversal attempts.
func (fb *FilesystemBackend) resolve(path string) (string, error) {
	joined := filepath.Join(fb.rootDir, filepath.Clean("/"+path))
	rel, err := filepath.Rel(fb.rootDir, joined)
	if err != nil {
		return "", fmt.Errorf("%s: %s", ErrPermissionDenied, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("%s: path escapes root", ErrPermissionDenied)
	}
	return joined, nil
}

func fileInfoFromEntry(root, full string, d fs.DirEntry) FileInfo {
	info := FileInfo{Path: full}
	if fi, err := d.Info(); err == nil {
		info.IsDir = d.IsDir()
		info.Size = fi.Size()
		info.Modified = fi.ModTime().Format(time.RFC3339)
		if !d.IsDir() {
			info.Extension = filepath.Ext(d.Name())
		}
	}
	rel, _ := filepath.Rel(root, full)
	info.Path = rel
	return info
}

// LS lists directory entries at path.
func (fb *FilesystemBackend) LS(_ context.Context, path string) *LsResult {
	abs, err := fb.resolve(path)
	if err != nil {
		return &LsResult{Error: err.Error()}
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return &LsResult{Error: ErrFileNotFound.String()}
		}
		return &LsResult{Error: err.Error()}
	}
	result := &LsResult{Entries: make([]FileInfo, 0, len(entries))}
	for _, e := range entries {
		result.Entries = append(result.Entries, fileInfoFromEntry(fb.rootDir, filepath.Join(abs, e.Name()), e))
	}
	return result
}

// Read reads file content with line-based pagination. Offset is 0-indexed;
// limit of 0 means no limit.
func (fb *FilesystemBackend) Read(_ context.Context, path string, offset, limit int) *ReadResult {
	abs, err := fb.resolve(path)
	if err != nil {
		return &ReadResult{Error: err.Error()}
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return &ReadResult{Error: ErrFileNotFound.String()}
		}
		if info, statErr := os.Stat(abs); statErr == nil && info.IsDir() {
			return &ReadResult{Error: ErrIsDirectory.String()}
		}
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
	return &ReadResult{
		FileData: &FileData{
			Content:  strings.Join(lines[offset:end], "\n"),
			Encoding: "utf-8",
		},
	}
}

// Write creates or overwrites a file at path with content.
func (fb *FilesystemBackend) Write(_ context.Context, path, content string) *WriteResult {
	abs, err := fb.resolve(path)
	if err != nil {
		return &WriteResult{Error: err.Error()}
	}
	_, statErr := os.Stat(abs)
	created := os.IsNotExist(statErr)
	if !created && !fb.allowOverwrite {
		return &WriteResult{Error: ErrAlreadyExists.String()}
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
		return &WriteResult{Error: err.Error()}
	}
	if err := os.WriteFile(abs, []byte(content), 0644); err != nil {
		return &WriteResult{Error: err.Error()}
	}
	rel, _ := filepath.Rel(fb.rootDir, abs)
	return &WriteResult{Path: rel, Created: created}
}

// Edit performs exact string replacement in an existing file.
func (fb *FilesystemBackend) Edit(_ context.Context, path, oldStr, newStr string, replaceAll bool) *EditResult {
	abs, err := fb.resolve(path)
	if err != nil {
		return &EditResult{Error: err.Error()}
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return &EditResult{Error: ErrFileNotFound.String()}
		}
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
	if err := os.WriteFile(abs, []byte(replaced), 0644); err != nil {
		return &EditResult{Error: err.Error()}
	}
	occ := count
	if !replaceAll && occ > 1 {
		occ = 1
	}
	return &EditResult{Path: path, Occurrences: occ}
}

// Glob finds files matching a glob pattern under path.
func (fb *FilesystemBackend) Glob(_ context.Context, pattern, path string) *GlobResult {
	abs, err := fb.resolve(path)
	if err != nil {
		return &GlobResult{Error: err.Error()}
	}
	info, statErr := os.Stat(abs)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			return &GlobResult{Error: ErrFileNotFound.String()}
		}
		return &GlobResult{Error: statErr.Error()}
	}
	if !info.IsDir() {
		return &GlobResult{Error: ErrIsDirectory.String()}
	}

	var matches []FileInfo
	walkErr := filepath.WalkDir(abs, func(walkPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		matched, _ := filepath.Match(pattern, d.Name())
		if matched {
			matches = append(matches, fileInfoFromEntry(fb.rootDir, walkPath, d))
		}
		return nil
	})
	if walkErr != nil {
		return &GlobResult{Error: walkErr.Error()}
	}
	return &GlobResult{Matches: matches}
}

// Grep performs literal string search across files under path, optionally
// filtered by glob pattern.
func (fb *FilesystemBackend) Grep(_ context.Context, pattern, path, glob string) *GrepResult {
	abs, err := fb.resolve(path)
	if err != nil {
		return &GrepResult{Error: err.Error()}
	}
	info, statErr := os.Stat(abs)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			return &GrepResult{Error: ErrFileNotFound.String()}
		}
		return &GrepResult{Error: statErr.Error()}
	}

	var results []GrepMatch

	if !info.IsDir() {
		if glob != "" {
			if m, _ := filepath.Match(glob, filepath.Base(abs)); !m {
				return &GrepResult{}
			}
		}
		return &GrepResult{Matches: grepInFile(fb.rootDir, abs, pattern)}
	}

	_ = filepath.WalkDir(abs, func(walkPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		if glob != "" {
			if m, _ := filepath.Match(glob, d.Name()); !m {
				return nil
			}
		}
		results = append(results, grepInFile(fb.rootDir, walkPath, pattern)...)
		return nil
	})

	return &GrepResult{Matches: results}
}

func grepInFile(root, absPath, pattern string) []GrepMatch {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil
	}
	rel, _ := filepath.Rel(root, absPath)
	lines := strings.Split(string(data), "\n")
	var matches []GrepMatch
	for i, line := range lines {
		if strings.Contains(line, pattern) {
			matches = append(matches, GrepMatch{Path: rel, Line: i + 1, Text: line})
		}
	}
	return matches
}
