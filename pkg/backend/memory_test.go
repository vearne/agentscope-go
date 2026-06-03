package backend

import (
	"context"
	"strings"
	"testing"
)

func TestMemoryBackend_WriteAndRead(t *testing.T) {
	m := NewMemoryBackend()
	ctx := context.Background()

	wr := m.Write(ctx, "/hello.txt", "hello world")
	if wr.Error != "" {
		t.Fatalf("Write failed: %s", wr.Error)
	}
	if !wr.Created {
		t.Error("expected Created=true")
	}
	if wr.Path != "/hello.txt" {
		t.Errorf("Path = %q, want /hello.txt", wr.Path)
	}

	rr := m.Read(ctx, "/hello.txt", 0, 0)
	if rr.Error != "" {
		t.Fatalf("Read failed: %s", rr.Error)
	}
	if rr.FileData.Content != "hello world" {
		t.Errorf("Content = %q, want %q", rr.FileData.Content, "hello world")
	}
	if rr.FileData.Encoding != "utf-8" {
		t.Errorf("Encoding = %q, want utf-8", rr.FileData.Encoding)
	}
}

func TestMemoryBackend_WriteExisting(t *testing.T) {
	m := NewMemoryBackend()
	ctx := context.Background()

	m.Write(ctx, "/file.txt", "first")
	wr := m.Write(ctx, "/file.txt", "second")
	if wr.Error != ErrAlreadyExists.String() {
		t.Errorf("Error = %q, want %q", wr.Error, ErrAlreadyExists)
	}
}

func TestMemoryBackend_ReadNotFound(t *testing.T) {
	m := NewMemoryBackend()
	ctx := context.Background()

	rr := m.Read(ctx, "/nope.txt", 0, 0)
	if rr.Error != ErrFileNotFound.String() {
		t.Errorf("Error = %q, want %q", rr.Error, ErrFileNotFound)
	}
	if rr.FileData != nil {
		t.Error("FileData should be nil for not-found")
	}
}

func TestMemoryBackend_ReadWithOffset(t *testing.T) {
	m := NewMemoryBackend()
	ctx := context.Background()

	content := "line0\nline1\nline2\nline3\nline4"
	m.Write(ctx, "/data.txt", content)

	rr := m.Read(ctx, "/data.txt", 2, 2)
	if rr.Error != "" {
		t.Fatalf("Read failed: %s", rr.Error)
	}
	want := "line2\nline3"
	if rr.FileData.Content != want {
		t.Errorf("Content = %q, want %q", rr.FileData.Content, want)
	}
}

func TestMemoryBackend_Edit(t *testing.T) {
	m := NewMemoryBackend()
	ctx := context.Background()

	m.Write(ctx, "/edit.txt", "foo bar baz")
	er := m.Edit(ctx, "/edit.txt", "bar", "QUX", false)
	if er.Error != "" {
		t.Fatalf("Edit failed: %s", er.Error)
	}
	if er.Occurrences != 1 {
		t.Errorf("Occurrences = %d, want 1", er.Occurrences)
	}

	rr := m.Read(ctx, "/edit.txt", 0, 0)
	if rr.FileData.Content != "foo QUX baz" {
		t.Errorf("Content = %q, want %q", rr.FileData.Content, "foo QUX baz")
	}
}

func TestMemoryBackend_EditNotFound(t *testing.T) {
	m := NewMemoryBackend()
	ctx := context.Background()

	er := m.Edit(ctx, "/missing.txt", "a", "b", false)
	if er.Error != ErrFileNotFound.String() {
		t.Errorf("Error = %q, want %q", er.Error, ErrFileNotFound)
	}
}

func TestMemoryBackend_EditReplaceAll(t *testing.T) {
	m := NewMemoryBackend()
	ctx := context.Background()

	m.Write(ctx, "/ra.txt", "aaa bbb aaa ccc aaa")
	er := m.Edit(ctx, "/ra.txt", "aaa", "XXX", true)
	if er.Error != "" {
		t.Fatalf("Edit failed: %s", er.Error)
	}
	if er.Occurrences != 3 {
		t.Errorf("Occurrences = %d, want 3", er.Occurrences)
	}

	rr := m.Read(ctx, "/ra.txt", 0, 0)
	if rr.FileData.Content != "XXX bbb XXX ccc XXX" {
		t.Errorf("Content = %q, want %q", rr.FileData.Content, "XXX bbb XXX ccc XXX")
	}
}

func TestMemoryBackend_LS(t *testing.T) {
	m := NewMemoryBackend()
	ctx := context.Background()

	m.Write(ctx, "/src/main.go", "package main")
	m.Write(ctx, "/src/util.go", "package main")
	m.Write(ctx, "/readme.md", "hello")

	ls := m.LS(ctx, "/src")
	if ls.Error != "" {
		t.Fatalf("LS failed: %s", ls.Error)
	}
	if len(ls.Entries) != 2 {
		t.Fatalf("len(Entries) = %d, want 2", len(ls.Entries))
	}

	paths := make(map[string]bool)
	for _, e := range ls.Entries {
		paths[e.Path] = true
	}
	if !paths["/src/main.go"] || !paths["/src/util.go"] {
		t.Errorf("Entries = %+v, want main.go and util.go", ls.Entries)
	}
}

func TestMemoryBackend_LSRoot(t *testing.T) {
	m := NewMemoryBackend()
	ctx := context.Background()

	m.Write(ctx, "/a.txt", "a")
	m.Write(ctx, "/sub/b.txt", "b")

	ls := m.LS(ctx, "/")
	if ls.Error != "" {
		t.Fatalf("LS / failed: %s", ls.Error)
	}
	if len(ls.Entries) != 2 {
		t.Fatalf("len(Entries) = %d, want 2", len(ls.Entries))
	}

	dirs := 0
	files := 0
	for _, e := range ls.Entries {
		if e.IsDir {
			dirs++
		} else {
			files++
		}
	}
	if files != 1 {
		t.Errorf("files = %d, want 1", files)
	}
	if dirs != 1 {
		t.Errorf("dirs = %d, want 1", dirs)
	}
}

func TestMemoryBackend_LSNotFound(t *testing.T) {
	m := NewMemoryBackend()
	ctx := context.Background()

	ls := m.LS(ctx, "/nonexistent")
	if ls.Error != ErrFileNotFound.String() {
		t.Errorf("Error = %q, want %q", ls.Error, ErrFileNotFound)
	}
}

func TestMemoryBackend_Glob(t *testing.T) {
	m := NewMemoryBackend()
	ctx := context.Background()

	m.Write(ctx, "/src/main.go", "code")
	m.Write(ctx, "/src/util.go", "code")
	m.Write(ctx, "/src/readme.md", "text")

	gr := m.Glob(ctx, "*.go", "/src")
	if gr.Error != "" {
		t.Fatalf("Glob failed: %s", gr.Error)
	}
	if len(gr.Matches) != 2 {
		t.Fatalf("len(Matches) = %d, want 2", len(gr.Matches))
	}
	for _, match := range gr.Matches {
		if !strings.HasSuffix(match.Path, ".go") {
			t.Errorf("Match path %q should end with .go", match.Path)
		}
	}
}

func TestMemoryBackend_Grep(t *testing.T) {
	m := NewMemoryBackend()
	ctx := context.Background()

	m.Write(ctx, "/a.txt", "hello world\nhello again")
	m.Write(ctx, "/b.txt", "no match here")

	gr := m.Grep(ctx, "hello", "/", "")
	if gr.Error != "" {
		t.Fatalf("Grep failed: %s", gr.Error)
	}
	if len(gr.Matches) != 2 {
		t.Fatalf("len(Matches) = %d, want 2", len(gr.Matches))
	}
	for _, match := range gr.Matches {
		if !strings.Contains(match.Text, "hello") {
			t.Errorf("Match text %q should contain 'hello'", match.Text)
		}
		if match.Line < 1 {
			t.Errorf("Line = %d, want >= 1", match.Line)
		}
	}
}

func TestMemoryBackend_GrepWithGlob(t *testing.T) {
	m := NewMemoryBackend()
	ctx := context.Background()

	m.Write(ctx, "/a.go", "TODO: fix this")
	m.Write(ctx, "/a.txt", "TODO: not this")

	gr := m.Grep(ctx, "TODO", "/", "*.go")
	if gr.Error != "" {
		t.Fatalf("Grep failed: %s", gr.Error)
	}
	if len(gr.Matches) != 1 {
		t.Fatalf("len(Matches) = %d, want 1", len(gr.Matches))
	}
	if gr.Matches[0].Path != "/a.go" {
		t.Errorf("Path = %q, want /a.go", gr.Matches[0].Path)
	}
}

func TestMemoryBackend_GrepNoMatch(t *testing.T) {
	m := NewMemoryBackend()
	ctx := context.Background()

	m.Write(ctx, "/a.txt", "hello world")
	gr := m.Grep(ctx, "xyzzy", "/", "")
	if gr.Error != "" {
		t.Fatalf("Grep returned error: %s", gr.Error)
	}
	if len(gr.Matches) != 0 {
		t.Errorf("len(Matches) = %d, want 0", len(gr.Matches))
	}
}
