package backend

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilesystemBackend_WriteAndRead(t *testing.T) {
	root := t.TempDir()
	fb := NewFilesystemBackend(root)
	ctx := context.Background()

	wr := fb.Write(ctx, "hello.txt", "hello world")
	if wr.Error != "" {
		t.Fatalf("Write failed: %s", wr.Error)
	}
	if !wr.Created {
		t.Error("expected Created=true")
	}

	rr := fb.Read(ctx, "hello.txt", 0, 0)
	if rr.Error != "" {
		t.Fatalf("Read failed: %s", rr.Error)
	}
	if rr.FileData.Content != "hello world" {
		t.Errorf("Content = %q, want %q", rr.FileData.Content, "hello world")
	}
}

func TestFilesystemBackend_WriteExisting(t *testing.T) {
	root := t.TempDir()
	fb := NewFilesystemBackend(root)
	ctx := context.Background()

	fb.Write(ctx, "file.txt", "first")
	wr := fb.Write(ctx, "file.txt", "second")
	if wr.Error != ErrAlreadyExists.String() {
		t.Errorf("Error = %q, want %q", wr.Error, ErrAlreadyExists)
	}

	data, _ := os.ReadFile(filepath.Join(root, "file.txt"))
	if string(data) != "first" {
		t.Errorf("file content changed despite error: %q", string(data))
	}
}

func TestFilesystemBackend_AllowOverwrite(t *testing.T) {
	root := t.TempDir()
	fb := NewFilesystemBackend(root, WithFilesystemAllowOverwrite(true))
	ctx := context.Background()

	fb.Write(ctx, "file.txt", "first")
	wr := fb.Write(ctx, "file.txt", "second")
	if wr.Error != "" {
		t.Fatalf("Write with overwrite failed: %s", wr.Error)
	}
	if wr.Created {
		t.Error("Created should be false on overwrite")
	}

	rr := fb.Read(ctx, "file.txt", 0, 0)
	if rr.FileData.Content != "second" {
		t.Errorf("Content = %q, want %q", rr.FileData.Content, "second")
	}
}

func TestFilesystemBackend_PathTraversal(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "secret.txt"), []byte("secret"), 0644)
	fb := NewFilesystemBackend(root)
	ctx := context.Background()

	rr := fb.Read(ctx, "../../../etc/passwd", 0, 0)
	if rr.Error == "" {
		t.Error("expected error for path traversal, got nil")
	}
	// The path is cleaned to /etc/passwd which resolves to <root>/etc/passwd,
	// so it's effectively file_not_found. Any error means the traversal was blocked.
}

func TestFilesystemBackend_ReadNotFound(t *testing.T) {
	root := t.TempDir()
	fb := NewFilesystemBackend(root)
	ctx := context.Background()

	rr := fb.Read(ctx, "nope.txt", 0, 0)
	if rr.Error != ErrFileNotFound.String() {
		t.Errorf("Error = %q, want %q", rr.Error, ErrFileNotFound)
	}
}

func TestFilesystemBackend_ReadWithOffset(t *testing.T) {
	root := t.TempDir()
	fb := NewFilesystemBackend(root)
	ctx := context.Background()

	content := "line0\nline1\nline2\nline3"
	fb.Write(ctx, "data.txt", content)

	rr := fb.Read(ctx, "data.txt", 1, 2)
	if rr.Error != "" {
		t.Fatalf("Read failed: %s", rr.Error)
	}
	want := "line1\nline2"
	if rr.FileData.Content != want {
		t.Errorf("Content = %q, want %q", rr.FileData.Content, want)
	}
}

func TestFilesystemBackend_Edit(t *testing.T) {
	root := t.TempDir()
	fb := NewFilesystemBackend(root, WithFilesystemAllowOverwrite(true))
	ctx := context.Background()

	fb.Write(ctx, "edit.txt", "foo bar baz")
	er := fb.Edit(ctx, "edit.txt", "bar", "QUX", false)
	if er.Error != "" {
		t.Fatalf("Edit failed: %s", er.Error)
	}
	if er.Occurrences != 1 {
		t.Errorf("Occurrences = %d, want 1", er.Occurrences)
	}

	rr := fb.Read(ctx, "edit.txt", 0, 0)
	if rr.FileData.Content != "foo QUX baz" {
		t.Errorf("Content = %q, want %q", rr.FileData.Content, "foo QUX baz")
	}
}

func TestFilesystemBackend_EditNotFound(t *testing.T) {
	root := t.TempDir()
	fb := NewFilesystemBackend(root)
	ctx := context.Background()

	er := fb.Edit(ctx, "missing.txt", "a", "b", false)
	if er.Error != ErrFileNotFound.String() {
		t.Errorf("Error = %q, want %q", er.Error, ErrFileNotFound)
	}
}

func TestFilesystemBackend_LS(t *testing.T) {
	root := t.TempDir()
	fb := NewFilesystemBackend(root, WithFilesystemAllowOverwrite(true))
	ctx := context.Background()

	os.MkdirAll(filepath.Join(root, "sub"), 0755)
	os.WriteFile(filepath.Join(root, "sub", "a.go"), []byte("code"), 0644)
	os.WriteFile(filepath.Join(root, "sub", "b.txt"), []byte("text"), 0644)

	ls := fb.LS(ctx, "sub")
	if ls.Error != "" {
		t.Fatalf("LS failed: %s", ls.Error)
	}
	if len(ls.Entries) != 2 {
		t.Fatalf("len(Entries) = %d, want 2", len(ls.Entries))
	}
}

func TestFilesystemBackend_LSNotFound(t *testing.T) {
	root := t.TempDir()
	fb := NewFilesystemBackend(root)
	ctx := context.Background()

	ls := fb.LS(ctx, "nonexistent")
	if ls.Error != ErrFileNotFound.String() {
		t.Errorf("Error = %q, want %q", ls.Error, ErrFileNotFound)
	}
}

func TestFilesystemBackend_Glob(t *testing.T) {
	root := t.TempDir()
	fb := NewFilesystemBackend(root, WithFilesystemAllowOverwrite(true))
	ctx := context.Background()

	os.WriteFile(filepath.Join(root, "a.go"), []byte("code"), 0644)
	os.WriteFile(filepath.Join(root, "b.txt"), []byte("text"), 0644)
	os.WriteFile(filepath.Join(root, "c.go"), []byte("code"), 0644)

	gr := fb.Glob(ctx, "*.go", ".")
	if gr.Error != "" {
		t.Fatalf("Glob failed: %s", gr.Error)
	}
	if len(gr.Matches) != 2 {
		t.Fatalf("len(Matches) = %d, want 2", len(gr.Matches))
	}
	for _, m := range gr.Matches {
		if !strings.HasSuffix(m.Path, ".go") {
			t.Errorf("Match path %q should end with .go", m.Path)
		}
	}
}

func TestFilesystemBackend_Grep(t *testing.T) {
	root := t.TempDir()
	fb := NewFilesystemBackend(root, WithFilesystemAllowOverwrite(true))
	ctx := context.Background()

	os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello world\nhello again"), 0644)
	os.WriteFile(filepath.Join(root, "b.txt"), []byte("no match here"), 0644)

	gr := fb.Grep(ctx, "hello", ".", "")
	if gr.Error != "" {
		t.Fatalf("Grep failed: %s", gr.Error)
	}
	if len(gr.Matches) != 2 {
		t.Fatalf("len(Matches) = %d, want 2", len(gr.Matches))
	}
	for _, m := range gr.Matches {
		if !strings.Contains(m.Text, "hello") {
			t.Errorf("Match text %q should contain 'hello'", m.Text)
		}
	}
}

func TestFilesystemBackend_GrepWithGlob(t *testing.T) {
	root := t.TempDir()
	fb := NewFilesystemBackend(root, WithFilesystemAllowOverwrite(true))
	ctx := context.Background()

	os.WriteFile(filepath.Join(root, "a.go"), []byte("TODO: fix this"), 0644)
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("TODO: not this"), 0644)

	gr := fb.Grep(ctx, "TODO", ".", "*.go")
	if gr.Error != "" {
		t.Fatalf("Grep failed: %s", gr.Error)
	}
	if len(gr.Matches) != 1 {
		t.Fatalf("len(Matches) = %d, want 1", len(gr.Matches))
	}
	if !strings.HasSuffix(gr.Matches[0].Path, "a.go") {
		t.Errorf("Path = %q, should end with a.go", gr.Matches[0].Path)
	}
}

func TestFilesystemBackend_WriteSubdir(t *testing.T) {
	root := t.TempDir()
	fb := NewFilesystemBackend(root)
	ctx := context.Background()

	wr := fb.Write(ctx, "sub/dir/file.txt", "nested content")
	if wr.Error != "" {
		t.Fatalf("Write to subdir failed: %s", wr.Error)
	}
	if !wr.Created {
		t.Error("expected Created=true")
	}

	rr := fb.Read(ctx, "sub/dir/file.txt", 0, 0)
	if rr.FileData.Content != "nested content" {
		t.Errorf("Content = %q, want %q", rr.FileData.Content, "nested content")
	}
}
