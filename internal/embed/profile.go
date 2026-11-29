package embed

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/54rt1n/glyph/internal/config"
)

// LocalProfile returns a cache identity for the configured local assets.
// It does not load a model or download anything.
func LocalProfile(s config.Settings) (key, model string, ready bool) {
	model = Resolve(s.Model)
	if model == "" {
		return "none", "", false
	}
	for _, part := range strings.Split(model, "/") {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "\\:") {
			return "invalid:" + model, model, false
		}
	}
	dir, err := config.ModelCacheDir(model)
	if err != nil {
		return "missing:" + model, model, false
	}
	key = model
	for _, name := range []string{weightsFile, tokenizerFile} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || !info.Mode().IsRegular() {
			return "missing:" + model, model, false
		}
		key += fmt.Sprintf("/%s:%d:%d", name, info.Size(), info.ModTime().UnixNano())
	}
	return key, model, true
}
