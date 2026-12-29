package mcp

import (
	"strings"

	"orbit/internal/bubble"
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

// normalizeDir and dirContains use the bubble package's folder rule, the same one the daemon
// applies to agent hook events.
func normalizeDir(p string) string { return bubble.NormalizeDir(p) }

func dirContains(base, child string) bool { return bubble.DirContains(base, child) }
