package backend

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestLocalShellBackend_ID(t *testing.T) {
	b := NewLocalShellBackend(t.TempDir())
	if b.ID() == "" {
		t.Error("ID() returned empty string")
	}
}

func TestLocalShellBackend_CustomID(t *testing.T) {
	b := NewLocalShellBackend(t.TempDir(), WithLocalShellID("custom-id-123"))
	if b.ID() != "custom-id-123" {
		t.Errorf("ID = %q, want %q", b.ID(), "custom-id-123")
	}
}

func TestLocalShellBackend_Execute(t *testing.T) {
	b := NewLocalShellBackend(t.TempDir())
	ctx := context.Background()

	resp := b.Execute(ctx, "echo hello", 10)
	if resp.ExitCode == nil {
		t.Fatal("ExitCode is nil")
	}
	if *resp.ExitCode != 0 {
		t.Errorf("ExitCode = %d, want 0", *resp.ExitCode)
	}
	if !strings.Contains(resp.Output, "hello") {
		t.Errorf("Output = %q, should contain 'hello'", resp.Output)
	}
}

func TestLocalShellBackend_ExecuteTimeout(t *testing.T) {
	b := NewLocalShellBackend(t.TempDir())
	ctx := context.Background()

	start := time.Now()
	resp := b.Execute(ctx, "sleep 10", 1)
	elapsed := time.Since(start)

	if elapsed > 5*time.Second {
		t.Errorf("command took %v, should have timed out in ~1s", elapsed)
	}
	if resp.Output == "" || !strings.Contains(resp.Output, "timed out") {
		t.Logf("Output = %q", resp.Output)
	}
	if resp.ExitCode == nil {
		t.Log("ExitCode is nil (command killed)")
	}
}

func TestLocalShellBackend_ExecuteExitCode(t *testing.T) {
	b := NewLocalShellBackend(t.TempDir())
	ctx := context.Background()

	resp := b.Execute(ctx, "exit 42", 10)
	if resp.ExitCode == nil {
		t.Fatal("ExitCode is nil")
	}
	if *resp.ExitCode != 42 {
		t.Errorf("ExitCode = %d, want 42", *resp.ExitCode)
	}
}

func TestLocalShellBackend_ExecuteMissing(t *testing.T) {
	b := NewLocalShellBackend(t.TempDir())
	ctx := context.Background()

	resp := b.Execute(ctx, "nonexistent_command_xyz_12345", 10)
	if resp.ExitCode != nil && *resp.ExitCode == 0 {
		t.Error("expected non-zero exit code for missing command")
	}
}

func TestLocalShellBackend_WriteAndRead(t *testing.T) {
	dir := t.TempDir()
	b := NewLocalShellBackend(dir)
	ctx := context.Background()

	wr := b.Write(ctx, "test.txt", "hello backend")
	if wr.Error != "" {
		t.Fatalf("Write failed: %s", wr.Error)
	}
	if !wr.Created {
		t.Error("expected Created=true")
	}

	rr := b.Read(ctx, "test.txt", 0, 0)
	if rr.Error != "" {
		t.Fatalf("Read failed: %s", rr.Error)
	}
	if rr.FileData.Content != "hello backend" {
		t.Errorf("Content = %q, want %q", rr.FileData.Content, "hello backend")
	}
}

func TestLocalShellBackend_ReadWithOffset(t *testing.T) {
	dir := t.TempDir()
	b := NewLocalShellBackend(dir)
	ctx := context.Background()

	content := "line0\nline1\nline2\nline3"
	b.Write(ctx, "data.txt", content)

	rr := b.Read(ctx, "data.txt", 1, 2)
	if rr.Error != "" {
		t.Fatalf("Read failed: %s", rr.Error)
	}
	want := "line1\nline2"
	if rr.FileData.Content != want {
		t.Errorf("Content = %q, want %q", rr.FileData.Content, want)
	}
}

func TestLocalShellBackend_Edit(t *testing.T) {
	dir := t.TempDir()
	b := NewLocalShellBackend(dir)
	ctx := context.Background()

	b.Write(ctx, "edit.txt", "foo bar baz")
	er := b.Edit(ctx, "edit.txt", "bar", "QUX", false)
	if er.Error != "" {
		t.Fatalf("Edit failed: %s", er.Error)
	}
	if er.Occurrences != 1 {
		t.Errorf("Occurrences = %d, want 1", er.Occurrences)
	}

	rr := b.Read(ctx, "edit.txt", 0, 0)
	if rr.FileData.Content != "foo QUX baz" {
		t.Errorf("Content = %q, want %q", rr.FileData.Content, "foo QUX baz")
	}
}

func TestLocalShellBackend_LS(t *testing.T) {
	dir := t.TempDir()
	b := NewLocalShellBackend(dir)
	ctx := context.Background()

	b.Write(ctx, "a.txt", "a")
	b.Write(ctx, "b.txt", "b")

	ls := b.LS(ctx, ".")
	if ls.Error != "" {
		t.Fatalf("LS failed: %s", ls.Error)
	}
	if len(ls.Entries) < 2 {
		t.Fatalf("len(Entries) = %d, want >= 2", len(ls.Entries))
	}
}

func TestLocalShellBackend_UploadDownload(t *testing.T) {
	dir := t.TempDir()
	b := NewLocalShellBackend(dir)
	ctx := context.Background()

	content := []byte("uploaded content")
	results := b.UploadFiles(ctx, []FileUpload{
		{Path: "uploaded.txt", Data: content},
	})
	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(results))
	}
	if results[0].Error != "" {
		t.Fatalf("Upload error: %s", results[0].Error)
	}

	downloads := b.DownloadFiles(ctx, []string{"uploaded.txt"})
	if len(downloads) != 1 {
		t.Fatalf("len(downloads) = %d, want 1", len(downloads))
	}
	if downloads[0].Error != "" {
		t.Fatalf("Download error: %s", downloads[0].Error)
	}
	if string(downloads[0].Content) != string(content) {
		t.Errorf("Content = %q, want %q", string(downloads[0].Content), string(content))
	}
}

func TestLocalShellBackend_DownloadMissing(t *testing.T) {
	dir := t.TempDir()
	b := NewLocalShellBackend(dir)
	ctx := context.Background()

	downloads := b.DownloadFiles(ctx, []string{"nonexistent.txt"})
	if len(downloads) != 1 {
		t.Fatalf("len(downloads) = %d, want 1", len(downloads))
	}
	if downloads[0].Error == "" {
		t.Error("expected error for missing file download")
	}
}

func TestLocalShellBackend_Glob(t *testing.T) {
	dir := t.TempDir()
	b := NewLocalShellBackend(dir)
	ctx := context.Background()

	b.Write(ctx, "a.go", "code")
	b.Write(ctx, "b.txt", "text")
	b.Write(ctx, "c.go", "code")

	gr := b.Glob(ctx, "*.go", ".")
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

func TestLocalShellBackend_Grep(t *testing.T) {
	dir := t.TempDir()
	b := NewLocalShellBackend(dir)
	ctx := context.Background()

	b.Write(ctx, "a.txt", "hello world\nhello again")
	b.Write(ctx, "b.txt", "no match")

	gr := b.Grep(ctx, "hello", ".", "")
	if gr.Error != "" {
		t.Fatalf("Grep failed: %s", gr.Error)
	}
	if len(gr.Matches) != 2 {
		t.Fatalf("len(Matches) = %d, want 2", len(gr.Matches))
	}
}
