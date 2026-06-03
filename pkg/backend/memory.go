package backend

import (
	"context"
	"path"
	"strings"
	"sync"
	"time"
)

type memFile struct {
	content    string
	encoding   string
	createdAt  string
	modifiedAt string
}

// MemoryBackend implements Backend with an in-memory map.
// Directories are implied by file paths, not stored as explicit nodes.
type MemoryBackend struct {
	mu    sync.RWMutex
	files map[string]*memFile
}

// NewMemoryBackend returns a ready-to-use MemoryBackend.
func NewMemoryBackend() *MemoryBackend {
	return &MemoryBackend{
		files: make(map[string]*memFile),
	}
}

func normalizePath(p string) string {
	if p == "" || p == "/" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return strings.TrimRight(p, "/")
}

func fileExtension(p string) string {
	base := path.Base(p)
	dot := strings.LastIndex(base, ".")
	if dot < 0 {
		return ""
	}
	return base[dot:]
}

func nowISO() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func (m *MemoryBackend) LS(_ context.Context, p string) *LsResult {
	p = normalizePath(p)

	m.mu.RLock()
	defer m.mu.RUnlock()

	seen := make(map[string]bool)
	var entries []FileInfo

	for fp := range m.files {
		if p != "/" && fp != p && !strings.HasPrefix(fp, p+"/") {
			continue
		}

		var rel string
		if p != "/" {
			rel = strings.TrimPrefix(fp, p+"/")
		} else {
			rel = strings.TrimPrefix(fp, "/")
		}
		if rel == "" {
			continue
		}

		parts := strings.SplitN(rel, "/", 2)
		name := parts[0]

		if seen[name] {
			continue
		}
		seen[name] = true

		if len(parts) == 1 {
			f := m.files[fp]
			entries = append(entries, FileInfo{
				Path:      p + "/" + name,
				IsDir:     false,
				Size:      int64(len(f.content)),
				Modified:  f.modifiedAt,
				Extension: fileExtension(name),
			})
		} else {
			dirPath := p + "/" + name
			if p == "/" {
				dirPath = "/" + name
			}
			entries = append(entries, FileInfo{
				Path:  dirPath,
				IsDir: true,
			})
		}
	}

	if len(entries) == 0 && p != "/" {
		if _, ok := m.files[p]; !ok {
			return &LsResult{Error: ErrFileNotFound.String()}
		}
		return &LsResult{Error: ErrIsDirectory.String()}
	}

	return &LsResult{Entries: entries}
}

// Read returns file content with line-based pagination (offset is 0-indexed, limit 0 = unlimited).
func (m *MemoryBackend) Read(_ context.Context, p string, offset, limit int) *ReadResult {
	p = normalizePath(p)

	m.mu.RLock()
	f, ok := m.files[p]
	m.mu.RUnlock()

	if !ok {
		return &ReadResult{Error: ErrFileNotFound.String()}
	}

	lines := strings.Split(f.content, "\n")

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

	selected := lines[offset:end]
	return &ReadResult{
		FileData: &FileData{
			Content:  strings.Join(selected, "\n"),
			Encoding: f.encoding,
		},
	}
}

// Write creates a new file. Returns ErrAlreadyExists if the file exists.
func (m *MemoryBackend) Write(_ context.Context, p, content string) *WriteResult {
	p = normalizePath(p)

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.files[p]; ok {
		return &WriteResult{Error: ErrAlreadyExists.String()}
	}

	ts := nowISO()
	m.files[p] = &memFile{
		content:    content,
		encoding:   "utf-8",
		createdAt:  ts,
		modifiedAt: ts,
	}

	return &WriteResult{
		Path:    p,
		Created: true,
	}
}

// Edit performs exact string replacement. With replaceAll=false only the first match is replaced.
func (m *MemoryBackend) Edit(_ context.Context, p, oldStr, newStr string, replaceAll bool) *EditResult {
	p = normalizePath(p)

	m.mu.Lock()
	defer m.mu.Unlock()

	f, ok := m.files[p]
	if !ok {
		return &EditResult{Error: ErrFileNotFound.String()}
	}

	count := strings.Count(f.content, oldStr)
	if count == 0 {
		return &EditResult{Path: p, Occurrences: 0}
	}

	if replaceAll {
		f.content = strings.ReplaceAll(f.content, oldStr, newStr)
	} else {
		f.content = strings.Replace(f.content, oldStr, newStr, 1)
	}
	f.modifiedAt = nowISO()

	return &EditResult{Path: p, Occurrences: count}
}

// Glob matches files against a simple glob pattern (* and **) under the given path.
func (m *MemoryBackend) Glob(_ context.Context, pattern, p string) *GlobResult {
	p = normalizePath(p)

	m.mu.RLock()
	defer m.mu.RUnlock()

	matched := globMatch(m.files, p, pattern)

	var result []FileInfo
	for _, fp := range matched {
		f := m.files[fp]
		result = append(result, FileInfo{
			Path:      fp,
			IsDir:     false,
			Size:      int64(len(f.content)),
			Modified:  f.modifiedAt,
			Extension: fileExtension(fp),
		})
	}

	return &GlobResult{Matches: result}
}

// Grep performs literal string search across files under path, optionally filtered by glob.
func (m *MemoryBackend) Grep(_ context.Context, pattern, p, glob string) *GrepResult {
	p = normalizePath(p)

	m.mu.RLock()
	defer m.mu.RUnlock()

	var candidates []string
	for fp := range m.files {
		if p == "/" || fp == p || strings.HasPrefix(fp, p+"/") {
			candidates = append(candidates, fp)
		}
	}

	if glob != "" {
		allowed := globMatch(m.files, p, glob)
		set := make(map[string]struct{}, len(allowed))
		for _, fp := range allowed {
			set[fp] = struct{}{}
		}
		var filtered []string
		for _, fp := range candidates {
			if _, ok := set[fp]; ok {
				filtered = append(filtered, fp)
			}
		}
		candidates = filtered
	}

	var matches []GrepMatch
	for _, fp := range candidates {
		f := m.files[fp]
		lines := strings.Split(f.content, "\n")
		for i, line := range lines {
			if strings.Contains(line, pattern) {
				matches = append(matches, GrepMatch{
					Path: fp,
					Line: i + 1,
					Text: line,
				})
			}
		}
	}

	return &GrepResult{Matches: matches}
}

func globMatch(files map[string]*memFile, base, pattern string) []string {
	var matches []string

	for fp := range files {
		var rel string
		if base == "/" {
			rel = strings.TrimPrefix(fp, "/")
		} else {
			if !strings.HasPrefix(fp, base+"/") && fp != base {
				continue
			}
			rel = strings.TrimPrefix(fp, base+"/")
		}
		if rel == "" {
			continue
		}

		if matchGlob(rel, pattern) {
			matches = append(matches, fp)
		}
	}

	return matches
}

func matchGlob(name, pattern string) bool {
	return globMatchParts(strings.Split(name, "/"), splitGlobPattern(pattern))
}

func splitGlobPattern(pattern string) []string {
	parts := strings.Split(pattern, "/")
	var result []string
	for _, p := range parts {
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

func globMatchParts(name, pattern []string) bool {
	for len(pattern) > 0 {
		seg := pattern[0]

		if seg == "**" {
			pattern = pattern[1:]
			if len(pattern) == 0 {
				return true
			}
			for i := 0; i <= len(name); i++ {
				if globMatchParts(name[i:], pattern) {
					return true
				}
			}
			return false
		}

		if len(name) == 0 {
			return false
		}

		if !matchSegment(name[0], seg) {
			return false
		}

		name = name[1:]
		pattern = pattern[1:]
	}

	return len(name) == 0
}

func matchSegment(name, pattern string) bool {
	pi, ni := 0, 0

	for pi < len(pattern) && ni < len(name) {
		if pattern[pi] == '*' {
			for pi < len(pattern) && pattern[pi] == '*' {
				pi++
			}
			if pi == len(pattern) {
				return true
			}
			for ni <= len(name) {
				if matchSegment(name[ni:], pattern[pi:]) {
					return true
				}
				ni++
			}
			return false
		}

		if name[ni] != pattern[pi] {
			return false
		}
		pi++
		ni++
	}

	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}

	return pi == len(pattern) && ni == len(name)
}
