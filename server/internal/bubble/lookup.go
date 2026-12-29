package bubble

import (
	"path/filepath"
	"runtime"
	"strings"
)

// BubbleForDir returns the bubble whose folder contains dir, or nil when none does. When several
// bubbles contain it (a root checkout and a worktree nested inside it), the most specific one, the
// longest path, wins. Hook events from agent CLIs carry only their working directory, so this is
// how Orbit tells which bubble an agent conversation belongs to.
func (m *Manager) BubbleForDir(dir string) *Bubble {
	return bubbleForDir(m.ListBubbles(), dir)
}

func bubbleForDir(bubbles []*Bubble, dir string) *Bubble {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	target := NormalizeDir(dir)
	var best *Bubble
	bestLen := -1
	for _, b := range bubbles {
		if b == nil || strings.TrimSpace(b.Path) == "" {
			continue
		}
		base := NormalizeDir(b.Path)
		if DirContains(base, target) && len(base) > bestLen {
			best, bestLen = b, len(base)
		}
	}
	return best
}

// NormalizeDir cleans a path for comparison. Windows paths are compared case-insensitively; other
// systems keep their case-sensitive semantics.
func NormalizeDir(p string) string {
	clean := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		clean = strings.ToLower(clean)
	}
	return clean
}

// DirContains reports whether child is base itself or lives inside it. Both must be normalized.
// `C:\work\app` never contains the sibling worktree `C:\work\app-feature-x`.
func DirContains(base, child string) bool {
	if child == base {
		return true
	}
	prefix := base
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return strings.HasPrefix(child, prefix)
}

// LookupWorkspace returns a registered workspace by ID or type, like GetWorkspace but without
// resolving its repository URL, so it never runs git (cheap enough for every list request).
func (m *Manager) LookupWorkspace(id string) (WorkspaceInfo, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if ws, ok := m.workspaces[WorkspaceType(id)]; ok {
		return cloneWorkspaceInfo(ws), true
	}
	for _, ws := range m.workspaces {
		if ws.ID == id {
			return cloneWorkspaceInfo(ws), true
		}
	}
	return WorkspaceInfo{}, false
}

// InWorkspace reports whether bubble b belongs to workspace ws.
func (b *Bubble) InWorkspace(ws WorkspaceInfo) bool {
	return b.Workspace == ws.Type || strings.EqualFold(string(b.Workspace), ws.ID)
}
