package mcp

import (
	"path/filepath"
	"runtime"
	"strings"
)

// bubbleForDir returns the bubble whose path contains dir, or nil when none
// does. A bubble only contains dir when both paths are equal or dir sits below
// the bubble path after a path separator, so `C:\work\app` never claims the
// sibling worktree `C:\work\app-feature-x`. When several bubbles contain dir
// (a root checkout and a worktree nested inside it), the most specific one —
// the longest path — wins, regardless of the order of the list.
func bubbleForDir(bubbles []map[string]interface{}, dir string) map[string]interface{} {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	target := normalizeDir(dir)

	var best map[string]interface{}
	bestLen := -1
	for _, b := range bubbles {
		p, _ := b["path"].(string)
		if strings.TrimSpace(p) == "" {
			continue
		}
		base := normalizeDir(p)
		if !dirContains(base, target) {
			continue
		}
		if len(base) > bestLen {
			best, bestLen = b, len(base)
		}
	}
	return best
}

// normalizeDir cleans a path for comparison. Windows paths are compared
// case-insensitively; other systems keep their case-sensitive semantics.
func normalizeDir(p string) string {
	clean := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		clean = strings.ToLower(clean)
	}
	return clean
}

// dirContains reports whether child is base itself or lives inside it.
func dirContains(base, child string) bool {
	if child == base {
		return true
	}
	prefix := base
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(child, prefix)
}
