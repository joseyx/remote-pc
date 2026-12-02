package bubble

import "strings"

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
