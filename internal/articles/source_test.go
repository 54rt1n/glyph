package articles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceBoundaryAndStatuses(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	write := func(root, path, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(outside, "private.md", "outside workspace")
	write(dir, "allowed.md", "héllo")
	write(dir, "large.txt", strings.Repeat("x", MaxBytes+1))
	write(dir, "unsupported.txt", "text\x00binary")
	if err := os.Symlink(filepath.Join(outside, "private.md"), filepath.Join(dir, "escape.md")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(dir, "allowed.md"), filepath.Join(dir, "alias.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := CanonicalPath(dir, dir, filepath.Join(outside, "private.md")); err == nil {
		t.Fatal("out-of-root path accepted")
	}
	if _, err := CanonicalPath(dir, dir, "x.pdf"); err == nil {
		t.Fatal("unsupported extension accepted")
	}
	if key, err := CanonicalPath(dir, dir, "./allowed.md"); err != nil || key != "allowed.md" {
		t.Fatalf("not normalized: %q %v", key, err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	want := map[string]string{"allowed.md": "ready", "large.txt": "oversize", "missing.md": "missing", "escape.md": "unsafe_symlink", "alias.md": "unsafe_symlink", "unsupported.txt": "unsupported_text"}
	paths := []string{}
	for key := range want {
		paths = append(paths, key)
	}
	got, err := Observe(t.Context(), root, paths)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range got {
		if want[in.Path] != in.Status {
			t.Fatalf("got %+v, want %s", in, want[in.Path])
		}
		if in.Path != "allowed.md" && (in.Text != "" || in.Fingerprint != "") {
			t.Fatalf("invalid source treated as read: %+v", in)
		}
	}
}
