// Package articles compiles evidence-backed phrase candidates from explicitly
// registered local articles. It does not infer definitions or entailments.
package articles

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxSources            = 32
	MaxBytes              = 1 << 20
	ExtractionVersion     = 6
	ReconciliationVersion = 3
)

type Source struct {
	Path        string `json:"path"`
	Status      string `json:"status"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Bytes       int    `json:"bytes,omitempty"`
}

type Input struct {
	Source
	Text string
	info fs.FileInfo
}

// CanonicalPath interprets an argument relative to the caller's current
// directory. Registration keys, citations and stored paths use slash form.
func CanonicalPath(root, cwd, path string) (string, error) {
	if path == "" || strings.IndexFunc(path, unicode.IsControl) >= 0 || !utf8.ValidString(path) {
		return "", fmt.Errorf("invalid article path %q", path)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return "", err
	}
	key := filepath.ToSlash(rel)
	if !validKey(key) {
		return "", fmt.Errorf("article must be a workspace-local .md or .txt file outside .glyph: %q", path)
	}
	return key, nil
}

func validKey(key string) bool {
	if !fs.ValidPath(key) || strings.Contains(key, "\\") || key == ".glyph" || strings.HasPrefix(key, ".glyph/") {
		return false
	}
	ext := strings.ToLower(filepath.Ext(key))
	return ext == ".md" || ext == ".txt"
}

// fileInfo rejects symlinks even when they point within the project. os.Root
// also guards the actual open against an out-of-root swap between syscalls.
func fileInfo(root *os.Root, key string) (fs.FileInfo, string) {
	if !validKey(key) {
		return nil, "unsupported"
	}
	parts := strings.Split(key, "/")
	for i := range parts {
		info, err := root.Lstat(filepath.FromSlash(strings.Join(parts[:i+1], "/")))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, "missing"
		}
		if err != nil {
			return nil, "unreadable"
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, "unsafe_symlink"
		}
		if i == len(parts)-1 {
			if !info.Mode().IsRegular() {
				return nil, "unsupported"
			}
			if info.Size() > MaxBytes {
				return nil, "oversize"
			}
			return info, "ready"
		}
		if !info.IsDir() {
			return nil, "unsupported"
		}
	}
	return nil, "unsupported"
}

func Inspect(root *os.Root, key string) Source {
	_, status := fileInfo(root, key)
	return Source{Path: key, Status: status}
}

func Observe(ctx context.Context, root *os.Root, paths []string) ([]Input, error) {
	out := make([]Input, 0, len(paths))
	for _, key := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s, err := readOne(root, key)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

var ErrChanged = errors.New("registered article changed during read")

func readOne(root *os.Root, key string) (Input, error) {
	info, status := fileInfo(root, key)
	in := Input{Source: Source{Path: key, Status: status}, info: info}
	if status != "ready" {
		return in, nil
	}
	f, err := openRegular(root, filepath.FromSlash(key))
	if err != nil {
		if _, now := fileInfo(root, key); now == "unsafe_symlink" || now == "missing" {
			return Input{}, ErrChanged
		}
		in.Status = "unreadable"
		return in, nil
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return Input{}, err
	}
	if !opened.Mode().IsRegular() || !sameObserved(info, opened) {
		return Input{}, ErrChanged
	}
	buf, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		in.Status = "unreadable"
		return in, nil
	}
	after, status := fileInfo(root, key)
	if status != "ready" || !sameObserved(info, after) {
		return Input{}, ErrChanged
	}
	if len(buf) > MaxBytes {
		in.Status = "oversize"
		return in, nil
	}
	if int64(len(buf)) != info.Size() {
		return Input{}, ErrChanged
	}
	if !utf8.Valid(buf) || strings.ContainsRune(string(buf), 0) {
		in.Status = "unsupported_text"
		return in, nil
	}
	in.Text = string(buf)
	in.Fingerprint = fmt.Sprintf("%x", sha256.Sum256(buf))
	in.Bytes = len(buf)
	return in, nil
}

func sameObserved(a, b fs.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime() == b.ModTime() && a.Mode() == b.Mode()
}

// StillObserved checks cheap filesystem identity at commit after the caller
// has rehashed all inputs outside the SQLite write transaction.
func StillObserved(root *os.Root, inputs []Input) bool {
	for _, in := range inputs {
		info, status := fileInfo(root, in.Path)
		if in.info != nil {
			if status != "ready" || !sameObserved(in.info, info) {
				return false
			}
		} else if status != in.Status {
			return false
		}
	}
	return true
}
