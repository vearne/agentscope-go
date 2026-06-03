package backend

import (
	"context"
	"testing"
)

func TestCompositeBackend_MountAndRoute(t *testing.T) {
	ctx := context.Background()

	memA := NewMemoryBackend()
	memB := NewMemoryBackend()
	fallback := NewMemoryBackend()

	c := NewCompositeBackend(fallback)
	c.Mount("/a", memA)
	c.Mount("/b", memB)

	memA.Write(ctx, "/a/file.txt", "from A")
	memB.Write(ctx, "/b/file.txt", "from B")

	rrA := c.Read(ctx, "/a/file.txt", 0, 0)
	if rrA.Error != "" {
		t.Fatalf("Read /a/file.txt failed: %s", rrA.Error)
	}
	if rrA.FileData.Content != "from A" {
		t.Errorf("Content = %q, want %q", rrA.FileData.Content, "from A")
	}

	rrB := c.Read(ctx, "/b/file.txt", 0, 0)
	if rrB.Error != "" {
		t.Fatalf("Read /b/file.txt failed: %s", rrB.Error)
	}
	if rrB.FileData.Content != "from B" {
		t.Errorf("Content = %q, want %q", rrB.FileData.Content, "from B")
	}
}

func TestCompositeBackend_Fallback(t *testing.T) {
	ctx := context.Background()

	fallback := NewMemoryBackend()
	memA := NewMemoryBackend()

	c := NewCompositeBackend(fallback)
	c.Mount("/a", memA)

	fallback.Write(ctx, "/root.txt", "fallback content")

	rr := c.Read(ctx, "/root.txt", 0, 0)
	if rr.Error != "" {
		t.Fatalf("Read fallback failed: %s", rr.Error)
	}
	if rr.FileData.Content != "fallback content" {
		t.Errorf("Content = %q, want %q", rr.FileData.Content, "fallback content")
	}
}

func TestCompositeBackend_LongestPrefixMatch(t *testing.T) {
	ctx := context.Background()

	short := NewMemoryBackend()
	long := NewMemoryBackend()
	fallback := NewMemoryBackend()

	c := NewCompositeBackend(fallback)
	c.Mount("/x", short)
	c.Mount("/x/y", long)

	short.Write(ctx, "/x/file.txt", "short backend")
	long.Write(ctx, "/x/y/file.txt", "long backend")

	rrShort := c.Read(ctx, "/x/file.txt", 0, 0)
	if rrShort.Error != "" {
		t.Fatalf("Read /x/file.txt failed: %s", rrShort.Error)
	}
	if rrShort.FileData.Content != "short backend" {
		t.Errorf("Content = %q, want %q", rrShort.FileData.Content, "short backend")
	}

	rrLong := c.Read(ctx, "/x/y/file.txt", 0, 0)
	if rrLong.Error != "" {
		t.Fatalf("Read /x/y/file.txt failed: %s", rrLong.Error)
	}
	if rrLong.FileData.Content != "long backend" {
		t.Errorf("Content = %q, want %q", rrLong.FileData.Content, "long backend")
	}
}

func TestCompositeBackend_BoundaryCheck(t *testing.T) {
	ctx := context.Background()

	memWorkspace := NewMemoryBackend()
	fallback := NewMemoryBackend()

	c := NewCompositeBackend(fallback)
	c.Mount("/workspace", memWorkspace)

	memWorkspace.Write(ctx, "/workspace/file.txt", "workspace file")
	fallback.Write(ctx, "/workspace2/file.txt", "fallback file")

	rrW := c.Read(ctx, "/workspace/file.txt", 0, 0)
	if rrW.Error != "" {
		t.Fatalf("Read /workspace/file.txt failed: %s", rrW.Error)
	}
	if rrW.FileData.Content != "workspace file" {
		t.Errorf("Content = %q, want %q", rrW.FileData.Content, "workspace file")
	}

	rrF := c.Read(ctx, "/workspace2/file.txt", 0, 0)
	if rrF.Error != "" {
		t.Fatalf("Read /workspace2/file.txt failed: %s", rrF.Error)
	}
	if rrF.FileData.Content != "fallback file" {
		t.Errorf("Content = %q, want %q", rrF.FileData.Content, "fallback file")
	}
}

func TestCompositeBackend_WriteAndEdit(t *testing.T) {
	ctx := context.Background()

	memA := NewMemoryBackend()
	fallback := NewMemoryBackend()

	c := NewCompositeBackend(fallback)
	c.Mount("/a", memA)

	wr := c.Write(ctx, "/a/new.txt", "hello")
	if wr.Error != "" {
		t.Fatalf("Write failed: %s", wr.Error)
	}
	if !wr.Created {
		t.Error("expected Created=true")
	}

	er := c.Edit(ctx, "/a/new.txt", "hello", "world", false)
	if er.Error != "" {
		t.Fatalf("Edit failed: %s", er.Error)
	}

	rr := c.Read(ctx, "/a/new.txt", 0, 0)
	if rr.FileData.Content != "world" {
		t.Errorf("Content = %q, want %q", rr.FileData.Content, "world")
	}
}

func TestCompositeBackend_LS(t *testing.T) {
	ctx := context.Background()

	memA := NewMemoryBackend()
	fallback := NewMemoryBackend()

	c := NewCompositeBackend(fallback)
	c.Mount("/a", memA)

	memA.Write(ctx, "/a/file1.txt", "one")
	memA.Write(ctx, "/a/file2.txt", "two")

	ls := c.LS(ctx, "/a")
	if ls.Error != "" {
		t.Fatalf("LS failed: %s", ls.Error)
	}
	if len(ls.Entries) != 2 {
		t.Fatalf("len(Entries) = %d, want 2", len(ls.Entries))
	}
}

func TestCompositeBackend_Glob(t *testing.T) {
	ctx := context.Background()

	memA := NewMemoryBackend()
	fallback := NewMemoryBackend()

	c := NewCompositeBackend(fallback)
	c.Mount("/a", memA)

	memA.Write(ctx, "/a/file.go", "code")
	memA.Write(ctx, "/a/file.txt", "text")

	gr := c.Glob(ctx, "*.go", "/a")
	if gr.Error != "" {
		t.Fatalf("Glob failed: %s", gr.Error)
	}
	if len(gr.Matches) != 1 {
		t.Fatalf("len(Matches) = %d, want 1", len(gr.Matches))
	}
}

func TestCompositeBackend_Grep(t *testing.T) {
	ctx := context.Background()

	memA := NewMemoryBackend()
	fallback := NewMemoryBackend()

	c := NewCompositeBackend(fallback)
	c.Mount("/a", memA)

	memA.Write(ctx, "/a/file.txt", "findme here\nnope")

	gr := c.Grep(ctx, "findme", "/a", "")
	if gr.Error != "" {
		t.Fatalf("Grep failed: %s", gr.Error)
	}
	if len(gr.Matches) != 1 {
		t.Fatalf("len(Matches) = %d, want 1", len(gr.Matches))
	}
	if gr.Matches[0].Text != "findme here" {
		t.Errorf("Text = %q, want %q", gr.Matches[0].Text, "findme here")
	}
}
