package backend

import (
	"context"
	"strings"
)

// route maps a path prefix to a backend.
type route struct {
	prefix  string
	backend Backend
}

// CompositeBackend routes filesystem operations to different backends
// based on path prefix (longest-prefix match). Unmatched paths fall
// through to a fallback backend.
type CompositeBackend struct {
	routes   []route
	fallback Backend
}

// NewCompositeBackend creates a CompositeBackend that delegates to
// fallback when no mounted prefix matches.
func NewCompositeBackend(fallback Backend) *CompositeBackend {
	return &CompositeBackend{fallback: fallback}
}

// Mount registers a backend for the given path prefix and returns
// itself for chaining. Prefix "/workspace" matches "/workspace/foo"
// but not "/workspace2/foo".
func (c *CompositeBackend) Mount(prefix string, b Backend) *CompositeBackend {
	c.routes = append(c.routes, route{prefix: prefix, backend: b})
	return c
}

// match returns the backend whose prefix is the longest match for path.
func (c *CompositeBackend) match(path string) Backend {
	best := -1
	bestLen := 0
	for i, r := range c.routes {
		if !strings.HasPrefix(path, r.prefix) {
			continue
		}
		// Ensure the prefix ends at a "/" boundary: either the prefix
		// itself ends with "/", or the next character in path is "/",
		// or the path equals the prefix exactly.
		if len(path) == len(r.prefix) || path[len(r.prefix)] == '/' || strings.HasSuffix(r.prefix, "/") {
			if len(r.prefix) > bestLen {
				best = i
				bestLen = len(r.prefix)
			}
		}
	}
	if best >= 0 {
		return c.routes[best].backend
	}
	return c.fallback
}

func (c *CompositeBackend) LS(ctx context.Context, path string) *LsResult {
	return c.match(path).LS(ctx, path)
}

func (c *CompositeBackend) Read(ctx context.Context, path string, offset, limit int) *ReadResult {
	return c.match(path).Read(ctx, path, offset, limit)
}

func (c *CompositeBackend) Write(ctx context.Context, path, content string) *WriteResult {
	return c.match(path).Write(ctx, path, content)
}

func (c *CompositeBackend) Edit(ctx context.Context, path, oldStr, newStr string, replaceAll bool) *EditResult {
	return c.match(path).Edit(ctx, path, oldStr, newStr, replaceAll)
}

func (c *CompositeBackend) Glob(ctx context.Context, pattern, path string) *GlobResult {
	return c.match(path).Glob(ctx, pattern, path)
}

func (c *CompositeBackend) Grep(ctx context.Context, pattern, path, glob string) *GrepResult {
	return c.match(path).Grep(ctx, pattern, path, glob)
}
