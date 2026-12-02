package bubble

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type BubbleMeta struct {
	Priority   string `json:"priority,omitempty"`
	CustomRank int    `json:"customRank,omitempty"`
	TaskStatus string `json:"taskStatus,omitempty"`
}

type Manager struct {
	mu             sync.RWMutex
	dataDir        string
	workspacesPath string
	workspaces     map[WorkspaceType]WorkspaceInfo
	bubbles        map[string]*Bubble
	devCmds        map[string]*exec.Cmd
	metaPath       string
	metadata       map[string]BubbleMeta

	// taskDocMu serializes the read-modify-write of the bubbles' TASK.md (see taskdoc.go).
	taskDocMu sync.Mutex

	// onChange is notified after anything that changes the bubble list or a bubble's state, so the
	// Cockpit can refresh at once instead of waiting for its next poll. It must not block.
	onChange atomic.Pointer[func()]
	// onWorkspacesChange is notified after the workspace list changes. It must not block.
	onWorkspacesChange atomic.Pointer[func()]
}

func NewManager(dataDir ...string) *Manager {
	dir := "data"
	if len(dataDir) > 0 && dataDir[0] != "" {
		dir = dataDir[0]
	}

	metaPath := filepath.Join(dir, "bubbles_metadata.json")
	if _, err := os.Stat(metaPath); os.IsNotExist(err) {
		for _, fb := range []string{
			"bubbles_metadata.json",
			filepath.Join("data", "bubbles_metadata.json"),
			filepath.Join("..", "data", "bubbles_metadata.json"),
		} {
			if _, errFb := os.Stat(fb); errFb == nil {
				metaPath = fb
				break
			}
		}
	}

	wsPath := filepath.Join(dir, "workspaces.json")
	if _, err := os.Stat(wsPath); os.IsNotExist(err) {
		for _, fb := range []string{
			"workspaces.json",
			filepath.Join("data", "workspaces.json"),
			filepath.Join("..", "data", "workspaces.json"),
		} {
			if _, errFb := os.Stat(fb); errFb == nil {
				wsPath = fb
				break
			}
		}
	}

	m := &Manager{
		dataDir:        dir,
		workspacesPath: wsPath,
		workspaces:     make(map[WorkspaceType]WorkspaceInfo),
		bubbles:        make(map[string]*Bubble),
		devCmds:        make(map[string]*exec.Cmd),
		metaPath:       metaPath,
		metadata:       make(map[string]BubbleMeta),
	}
	m.loadMetadata()
	m.loadWorkspaces()
	m.ScanExistingBubbles()
	return m
}

func (m *Manager) loadWorkspaces() {
	data, err := os.ReadFile(m.workspacesPath)
	if err == nil {
		var list []WorkspaceInfo
		if err := json.Unmarshal(data, &list); err == nil && len(list) > 0 {
			for _, ws := range list {
				m.workspaces[ws.Type] = ws
			}
			return
		}
	}

	// Seed defaults if no workspaces.json exists
	m.seedDefaultWorkspaces()
	_ = m.saveWorkspacesLocked()
}

func (m *Manager) seedDefaultWorkspaces() {
	// If Jose's personal Work directories exist, configure Aditum and Brif
	if fi, err := os.Stat(`C:\Users\Jose\Documents\Work\Aditum`); err == nil && fi.IsDir() {
		m.workspaces[WorkspaceAditum] = WorkspaceInfo{
			ID:            "aditum",
			Name:          "Aditum",
			Type:          WorkspaceAditum,
			BasePath:      `C:\Users\Jose\Documents\Work\Aditum`,
			VaultAlias:    "aditum",
			DefaultBase:   "development",
			Description:   "Java / Spring Boot + MySQL 8.0 local (multi-schema) + Liquibase",
			DefaultPort:   8080,
			AllowedAgents: []string{AgentClaude},
		}
	}

	if fi, err := os.Stat(`C:\Users\Jose\Documents\Work\brif`); err == nil && fi.IsDir() {
		m.workspaces[WorkspaceBrif] = WorkspaceInfo{
			ID:            "brif",
			Name:          "Brif",
			Type:          WorkspaceBrif,
			BasePath:      `C:\Users\Jose\Documents\Work\brif`,
			VaultAlias:    "brif",
			DefaultBase:   "develop",
			Description:   "Django + Scrapy + Celery + GitLab (monorepo y worktrees)",
			DefaultPort:   8000,
			AllowedAgents: []string{AgentAgy},
		}
	}

	if fi, err := os.Stat(`C:\Users\Jose\Documents\Work`); err == nil && fi.IsDir() {
		m.workspaces[WorkspaceGeneral] = WorkspaceInfo{
			ID:            "general",
			Name:          "General",
			Type:          WorkspaceGeneral,
			BasePath:      `C:\Users\Jose\Documents\Work`,
			VaultAlias:    "aditum",
			DefaultBase:   "main",
			Description:   "Herramientas y proyectos generales",
			AllowedAgents: []string{AgentClaude, AgentAgy},
		}
	}
}

func (m *Manager) saveWorkspacesLocked() error {
	if m.workspacesPath == "" {
		return nil
	}
	_ = os.MkdirAll(filepath.Dir(m.workspacesPath), 0755)
	list := make([]WorkspaceInfo, 0, len(m.workspaces))
	for _, ws := range m.workspaces {
		list = append(list, ws)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Name < list[j].Name
	})
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.workspacesPath, data, 0644)
}

func detectRepoURL(basePath string) string {
	cmd := exec.Command("git", "-C", basePath, "config", "--get", "remote.origin.url")
	out, err := cmd.Output()
	if err == nil {
		return strings.TrimSpace(string(out))
	}
	return ""
}

func resolveWorkspaceRepo(ws *WorkspaceInfo) {
	if ws.RepoURL == "" && ws.BasePath != "" {
		repoDir := ws.BasePath
		if ws.Type == WorkspaceBrif {
			scrapperPath := filepath.Join(ws.BasePath, "brif-scrapper")
			if _, err := os.Stat(scrapperPath); err == nil {
				repoDir = scrapperPath
			}
		}
		ws.RepoURL = detectRepoURL(repoDir)
	}
}

func (m *Manager) AddWorkspace(ws WorkspaceInfo) error {
	defer m.notifyWorkspacesChange()
	defer m.notifyChange() // deferred first, so it runs after the unlock
	m.mu.Lock()
	defer m.mu.Unlock()

	if ws.ID == "" {
		ws.ID = strings.ToLower(strings.ReplaceAll(ws.Name, " ", "-"))
	}
	if ws.Type == "" {
		ws.Type = WorkspaceType(ws.ID)
	}
	if ws.BasePath == "" {
		return fmt.Errorf("se requiere la ruta base (basePath) del workspace")
	}

	ws.BasePath = filepath.Clean(ws.BasePath)
	if _, err := os.Stat(ws.BasePath); err != nil {
		return fmt.Errorf("la ruta no existe: %s", ws.BasePath)
	}

	normAgents, err := NormalizeAllowedAgents(ws.AllowedAgents)
	if err != nil {
		return err
	}
	ws.AllowedAgents = normAgents

	if ws.RepoURL == "" {
		resolveWorkspaceRepo(&ws)
	}

	m.workspaces[ws.Type] = ws
	if err := m.saveWorkspacesLocked(); err != nil {
		return err
	}

	m.scanWorkspaceLocked(ws)
	return nil
}

func (m *Manager) UpdateWorkspace(id string, ws WorkspaceInfo) error {
	defer m.notifyWorkspacesChange()
	defer m.notifyChange() // deferred first, so it runs after the unlock
	m.mu.Lock()
	defer m.mu.Unlock()

	wsKey := WorkspaceType(id)
	existing, ok := m.workspaces[wsKey]
	if !ok {
		for k, v := range m.workspaces {
			if v.ID == id {
				wsKey = k
				existing = v
				ok = true
				break
			}
		}
	}
	if !ok {
		return fmt.Errorf("workspace no encontrado: %s", id)
	}

	if ws.Name != "" {
		existing.Name = ws.Name
	}
	if ws.BasePath != "" {
		existing.BasePath = filepath.Clean(ws.BasePath)
	}
	if ws.DefaultBase != "" {
		existing.DefaultBase = ws.DefaultBase
	}
	if ws.DevCommand != "" {
		existing.DevCommand = ws.DevCommand
	}
	if ws.DefaultPort > 0 {
		existing.DefaultPort = ws.DefaultPort
	}
	if ws.Description != "" {
		existing.Description = ws.Description
	}
	if ws.VaultAlias != "" {
		existing.VaultAlias = ws.VaultAlias
	}
	if ws.RepoURL != "" {
		existing.RepoURL = ws.RepoURL
	}
	if ws.AllowedAgents != nil {
		normAgents, err := NormalizeAllowedAgents(ws.AllowedAgents)
		if err != nil {
			return err
		}
		existing.AllowedAgents = normAgents
	}

	m.workspaces[wsKey] = existing
	if err := m.saveWorkspacesLocked(); err != nil {
		return err
	}

	m.scanWorkspaceLocked(existing)
	return nil
}

func (m *Manager) LinkRepo(workspaceID, repoURL string) error {
	defer m.notifyWorkspacesChange()
	defer m.notifyChange() // deferred first, so it runs after the unlock
	m.mu.Lock()
	defer m.mu.Unlock()

	wsKey := WorkspaceType(workspaceID)
	ws, ok := m.workspaces[wsKey]
	if !ok {
		for k, v := range m.workspaces {
			if v.ID == workspaceID {
				wsKey = k
				ws = v
				ok = true
				break
			}
		}
	}
	if !ok {
		return fmt.Errorf("workspace no encontrado: %s", workspaceID)
	}

	repoURL = strings.TrimSpace(repoURL)
	repoDir := ws.BasePath
	if ws.Type == WorkspaceBrif {
		scrapperPath := filepath.Join(ws.BasePath, "brif-scrapper")
		if _, err := os.Stat(scrapperPath); err == nil {
			repoDir = scrapperPath
		}
	}

	if _, err := os.Stat(filepath.Join(repoDir, ".git")); os.IsNotExist(err) {
		_ = exec.Command("git", "-C", repoDir, "init").Run()
	}

	cmdCheck := exec.Command("git", "-C", repoDir, "remote", "get-url", "origin")
	if err := cmdCheck.Run(); err == nil {
		cmdSet := exec.Command("git", "-C", repoDir, "remote", "set-url", "origin", repoURL)
		if out, err := cmdSet.CombinedOutput(); err != nil {
			return fmt.Errorf("error al actualizar remote origin: %w (%s)", err, string(out))
		}
	} else {
		cmdAdd := exec.Command("git", "-C", repoDir, "remote", "add", "origin", repoURL)
		if out, err := cmdAdd.CombinedOutput(); err != nil {
			return fmt.Errorf("error al agregar remote origin: %w (%s)", err, string(out))
		}
	}

	ws.RepoURL = repoURL
	m.workspaces[wsKey] = ws
	return m.saveWorkspacesLocked()
}

func (m *Manager) DeleteWorkspace(id string) error {
	defer m.notifyWorkspacesChange()
	defer m.notifyChange() // deferred first, so it runs after the unlock
	m.mu.Lock()
	defer m.mu.Unlock()

	wsKey := WorkspaceType(id)
	if _, ok := m.workspaces[wsKey]; !ok {
		for k, v := range m.workspaces {
			if v.ID == id {
				wsKey = k
				break
			}
		}
	}

	delete(m.workspaces, wsKey)

	// Remove bubbles belonging to this workspace
	for bid, b := range m.bubbles {
		if b.Workspace == wsKey {
			delete(m.bubbles, bid)
		}
	}

	return m.saveWorkspacesLocked()
}

func (m *Manager) GetWorkspace(id string) (WorkspaceInfo, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	wsKey := WorkspaceType(id)
	if ws, ok := m.workspaces[wsKey]; ok {
		ws = cloneWorkspaceInfo(ws)
		resolveWorkspaceRepo(&ws)
		return ws, true
	}
	for _, ws := range m.workspaces {
		if ws.ID == id {
			ws = cloneWorkspaceInfo(ws)
			resolveWorkspaceRepo(&ws)
			return ws, true
		}
	}
	return WorkspaceInfo{}, false
}

func (m *Manager) ListWorkspaces() []WorkspaceInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]WorkspaceInfo, 0, len(m.workspaces))
	for _, ws := range m.workspaces {
		ws = cloneWorkspaceInfo(ws)
		resolveWorkspaceRepo(&ws)
		res = append(res, ws)
	}
	sort.Slice(res, func(i, j int) bool {
		return res[i].Name < res[j].Name
	})
	return res
}

func (m *Manager) GetWorkspaceBranches(workspaceID string) ([]BranchInfo, error) {
	m.mu.RLock()
	ws, ok := m.workspaces[WorkspaceType(workspaceID)]
	if !ok {
		for _, v := range m.workspaces {
			if v.ID == workspaceID {
				ws = v
				ok = true
				break
			}
		}
	}
	m.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("workspace no encontrado: %s", workspaceID)
	}

	repoDir := ws.BasePath
	if ws.Type == WorkspaceBrif {
		scrapperPath := filepath.Join(ws.BasePath, "brif-scrapper")
		if _, err := os.Stat(scrapperPath); err == nil {
			repoDir = scrapperPath
		}
	}

	cmd := exec.Command("git", "-C", repoDir, "branch", "-a", "--format=%(refname:short)")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("error al listar ramas: %w", err)
	}

	lines := strings.Split(string(out), "\n")
	branchMap := make(map[string]bool)
	var result []BranchInfo

	for _, line := range lines {
		name := strings.TrimSpace(line)
		if name == "" || strings.HasPrefix(name, "origin/HEAD") || strings.Contains(name, "HEAD detached") {
			continue
		}
		isRemote := strings.HasPrefix(name, "origin/")
		cleanName := strings.TrimPrefix(name, "origin/")
		if !branchMap[cleanName] {
			branchMap[cleanName] = true
			result = append(result, BranchInfo{
				Name:     cleanName,
				IsRemote: isRemote,
			})
		}
	}

	sort.Slice(result, func(i, j int) bool {
		a := result[i].Name
		b := result[j].Name
		prio := func(s string) int {
			switch strings.ToLower(s) {
			case "development":
				return 1
			case "develop":
				return 2
			case "main":
				return 3
			case "master":
				return 4
			default:
				return 100
			}
		}
		pa, pb := prio(a), prio(b)
		if pa != pb {
			return pa < pb
		}
		return strings.ToLower(a) < strings.ToLower(b)
	})

	return result, nil
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

func (m *Manager) DiscoverSqlDumps() []SqlDumpInfo {
	var candidates []string

	home, err := os.UserHomeDir()
	if err == nil {
		candidates = append(candidates, filepath.Join(home, "Downloads"))
	}
	candidates = append(candidates, `C:\Users\Jose\Downloads`, `C:\Users\Jose\Documents\Work`, `C:\Users\Jose\bin`)

	m.mu.RLock()
	for _, ws := range m.workspaces {
		if ws.BasePath != "" {
			candidates = append(candidates, ws.BasePath)
		}
	}
	m.mu.RUnlock()

	seen := make(map[string]bool)
	var dumps []SqlDumpInfo

	scanDir := func(dir string, maxDepth int, currentDepth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			fullPath := filepath.Join(dir, entry.Name())
			if entry.IsDir() {
				if currentDepth < maxDepth && !strings.HasPrefix(entry.Name(), ".") && entry.Name() != "node_modules" && entry.Name() != "target" && entry.Name() != ".git" {
					subEntries, err := os.ReadDir(fullPath)
					if err == nil {
						for _, sub := range subEntries {
							if !sub.IsDir() {
								lower := strings.ToLower(sub.Name())
								if strings.HasSuffix(lower, ".sql") || strings.HasSuffix(lower, ".sql.gz") {
									subPath := filepath.Join(fullPath, sub.Name())
									norm := strings.ToLower(filepath.Clean(subPath))
									if !seen[norm] {
										seen[norm] = true
										if fi, err := sub.Info(); err == nil {
											dumps = append(dumps, SqlDumpInfo{
												Path:    subPath,
												Name:    sub.Name(),
												Size:    fi.Size(),
												SizeStr: formatBytes(fi.Size()),
												ModTime: fi.ModTime(),
											})
										}
									}
								}
							}
						}
					}
				}
			} else {
				lower := strings.ToLower(entry.Name())
				if strings.HasSuffix(lower, ".sql") || strings.HasSuffix(lower, ".sql.gz") {
					norm := strings.ToLower(filepath.Clean(fullPath))
					if !seen[norm] {
						seen[norm] = true
						if fi, err := entry.Info(); err == nil {
							dumps = append(dumps, SqlDumpInfo{
								Path:    fullPath,
								Name:    entry.Name(),
								Size:    fi.Size(),
								SizeStr: formatBytes(fi.Size()),
								ModTime: fi.ModTime(),
							})
						}
					}
				}
			}
		}
	}

	for _, c := range candidates {
		norm := filepath.Clean(c)
		if fi, err := os.Stat(norm); err == nil && fi.IsDir() {
			scanDir(norm, 1, 0)
		}
	}

	sort.Slice(dumps, func(i, j int) bool {
		return dumps[i].ModTime.After(dumps[j].ModTime)
	})

	return dumps
}

func (m *Manager) ListBubbles() []*Bubble {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]*Bubble, 0, len(m.bubbles))
	for _, b := range m.bubbles {
		res = append(res, b)
	}
	sort.Slice(res, func(i, j int) bool {
		nameI := strings.ToLower(res[i].Name)
		nameJ := strings.ToLower(res[j].Name)
		if nameI == nameJ {
			return res[i].ID < res[j].ID
		}
		return nameI < nameJ
	})
	return res
}

// SnapshotBubbles returns value copies of the bubbles taken under the lock, so a background
// reader (e.g. the GitHub PR poller) never races with UpdateBubbleMetadata. Unlike ListBubbles it
// is unsorted; Metadata is cloned too.
func (m *Manager) SnapshotBubbles() []Bubble {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]Bubble, 0, len(m.bubbles))
	for _, b := range m.bubbles {
		cp := *b
		if b.Metadata != nil {
			cp.Metadata = make(map[string]string, len(b.Metadata))
			for k, v := range b.Metadata {
				cp.Metadata[k] = v
			}
		}
		res = append(res, cp)
	}
	return res
}

// SetOnChange registers the callback notified after bubbles or workspaces change.
func (m *Manager) SetOnChange(fn func()) {
	m.onChange.Store(&fn)
}

func (m *Manager) notifyChange() {
	if fn := m.onChange.Load(); fn != nil {
		(*fn)()
	}
}

// SetOnWorkspacesChange registers the callback notified after workspaces are added, edited or removed.
func (m *Manager) SetOnWorkspacesChange(fn func()) {
	m.onWorkspacesChange.Store(&fn)
}

func (m *Manager) notifyWorkspacesChange() {
	if fn := m.onWorkspacesChange.Load(); fn != nil {
		(*fn)()
	}
}

func (m *Manager) GetBubble(id string) (*Bubble, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	b, ok := m.bubbles[id]
	return b, ok
}

func (m *Manager) loadMetadata() {
	if m.metaPath == "" {
		return
	}
	data, err := os.ReadFile(m.metaPath)
	if err != nil {
		for _, fb := range []string{
			filepath.Join("data", "bubbles_metadata.json"),
			filepath.Join("..", "data", "bubbles_metadata.json"),
			"bubbles_metadata.json",
		} {
			if fb != m.metaPath {
				if d, errFb := os.ReadFile(fb); errFb == nil {
					data = d
					err = nil
					break
				}
			}
		}
	}
	if err != nil {
		return
	}
	_ = json.Unmarshal(data, &m.metadata)
}

func (m *Manager) saveMetadataLocked() error {
	if m.metaPath == "" {
		return nil
	}
	data, err := json.MarshalIndent(m.metadata, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.metaPath, data, 0644)
}

func (m *Manager) applyMetadata(b *Bubble) {
	if meta, ok := m.metadata[b.ID]; ok {
		b.Priority = meta.Priority
		b.CustomRank = meta.CustomRank
		b.TaskStatus = meta.TaskStatus
	}
}

func (m *Manager) UpdateBubbleMetadata(id string, priority *string, customRank *int, taskStatus *string) error {
	if taskStatus != nil {
		normalized, err := NormalizeTaskStatus(*taskStatus)
		if err != nil {
			return err
		}
		taskStatus = &normalized
	}
	defer m.notifyChange() // deferred first, so it runs after the unlock
	m.mu.Lock()
	defer m.mu.Unlock()

	meta := m.metadata[id]
	if priority != nil {
		meta.Priority = *priority
	}
	if customRank != nil {
		meta.CustomRank = *customRank
	}
	if taskStatus != nil {
		meta.TaskStatus = *taskStatus
	}
	m.metadata[id] = meta

	if b, ok := m.bubbles[id]; ok {
		b.Priority = meta.Priority
		b.CustomRank = meta.CustomRank
		b.TaskStatus = meta.TaskStatus
	}

	return m.saveMetadataLocked()
}

func (m *Manager) ReorderBubbles(orderedIDs []string) error {
	defer m.notifyChange() // deferred first, so it runs after the unlock
	m.mu.Lock()
	defer m.mu.Unlock()

	for rank, id := range orderedIDs {
		meta := m.metadata[id]
		meta.CustomRank = rank + 1
		m.metadata[id] = meta
		if b, ok := m.bubbles[id]; ok {
			b.CustomRank = rank + 1
		}
	}

	return m.saveMetadataLocked()
}

func (m *Manager) ScanExistingBubbles() {
	defer m.notifyChange() // deferred first, so it runs after the unlock
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, ws := range m.workspaces {
		m.scanWorkspaceLocked(ws)
	}
}

func (m *Manager) scanWorkspaceLocked(ws WorkspaceInfo) {
	if _, err := os.Stat(ws.BasePath); err != nil {
		return
	}

	// 1. Scan Aditum worktrees
	if ws.Type == WorkspaceAditum {
		m.scanGitWorktrees(WorkspaceAditum, ws.BasePath)
		return
	}

	// 2. Scan Brif workspace and worktrees
	if ws.Type == WorkspaceBrif {
		scrapperPath := filepath.Join(ws.BasePath, "brif-scrapper")
		var brifBranch string
		if _, err := os.Stat(scrapperPath); err == nil {
			cmd := exec.Command("git", "-C", scrapperPath, "rev-parse", "--abbrev-ref", "HEAD")
			if out, err := cmd.Output(); err == nil {
				brifBranch = strings.TrimSpace(string(out))
			}
		}
		if brifBranch == "" {
			brifBranch = "develop"
		}

		brifBubble := &Bubble{
			ID:         "brif-main",
			Name:       "Brif",
			Workspace:  WorkspaceBrif,
			Path:       ws.BasePath,
			Branch:     brifBranch,
			Port:       8000,
			Status:     StatusIdle,
			CreatedAt:  time.Now(),
			IsWorktree: false,
		}
		m.applyMetadata(brifBubble)
		m.bubbles["brif-main"] = brifBubble

		if _, err := os.Stat(scrapperPath); err == nil {
			m.scanGitWorktrees(WorkspaceBrif, scrapperPath)
		}
		return
	}

	// 3. Generic Git workspaces or custom workspaces
	cmd := exec.Command("git", "-C", ws.BasePath, "rev-parse", "--is-inside-work-tree")
	if out, err := cmd.Output(); err == nil && strings.TrimSpace(string(out)) == "true" {
		rootBranch := ws.DefaultBase
		if rootBranch == "" {
			rootBranch = "main"
		}
		bCmd := exec.Command("git", "-C", ws.BasePath, "rev-parse", "--abbrev-ref", "HEAD")
		if bOut, err := bCmd.Output(); err == nil {
			bStr := strings.TrimSpace(string(bOut))
			if bStr != "" {
				rootBranch = bStr
			}
		}

		rootID := fmt.Sprintf("%s-root", ws.ID)
		port := ws.DefaultPort
		rootBubble := &Bubble{
			ID:         rootID,
			Name:       ws.Name,
			Workspace:  ws.Type,
			Path:       ws.BasePath,
			Branch:     rootBranch,
			Port:       port,
			Status:     StatusIdle,
			CreatedAt:  time.Now(),
			IsWorktree: false,
		}
		m.applyMetadata(rootBubble)
		m.bubbles[rootID] = rootBubble

		m.scanGitWorktrees(ws.Type, ws.BasePath)
	}
}

func (m *Manager) scanGitWorktrees(wsType WorkspaceType, repoPath string) {
	cmd := exec.Command("git", "-C", repoPath, "worktree", "list", "--porcelain")
	out, err := cmd.Output()
	if err != nil {
		log.Printf("Failed to list worktrees for %s: %v", repoPath, err)
		return
	}

	scanner := bufio.NewScanner(bytes.NewReader(out))
	var currentPath, currentHead, currentBranch string
	var currentPrunable bool
	hasPrunable := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "worktree ") {
			currentPath = strings.TrimPrefix(line, "worktree ")
		} else if strings.HasPrefix(line, "HEAD ") {
			currentHead = strings.TrimPrefix(line, "HEAD ")
		} else if strings.HasPrefix(line, "branch ") {
			currentBranch = strings.TrimPrefix(line, "branch ")
			currentBranch = strings.TrimPrefix(currentBranch, "refs/heads/")
		} else if strings.HasPrefix(line, "prunable") {
			currentPrunable = true
			hasPrunable = true
		} else if line == "" && currentPath != "" {
			if !currentPrunable {
				m.registerDiscoveredWorktree(wsType, repoPath, currentPath, currentHead, currentBranch)
			}
			currentPath = ""
			currentHead = ""
			currentBranch = ""
			currentPrunable = false
		}
	}
	if currentPath != "" && !currentPrunable {
		m.registerDiscoveredWorktree(wsType, repoPath, currentPath, currentHead, currentBranch)
	}

	if hasPrunable {
		// Prune dead worktrees from Git automatically
		go func() {
			_ = exec.Command("git", "-C", repoPath, "worktree", "prune").Run()
		}()
	}
}

func (m *Manager) registerDiscoveredWorktree(wsType WorkspaceType, repoPath, wtPath, head, branch string) {
	normPath := filepath.Clean(wtPath)
	normRepo := filepath.Clean(repoPath)
	isRoot := strings.EqualFold(normPath, normRepo)

	// Worktree paths must actually exist on disk; if deleted or pruned outside, skip registering
	if !isRoot {
		if _, err := os.Stat(normPath); err != nil {
			return
		}
	}

	if wsType == WorkspaceBrif && isRoot {
		if b, ok := m.bubbles["brif-main"]; ok {
			b.Branch = branch
		}
		return
	}

	if wsType != WorkspaceAditum && isRoot {
		for _, b := range m.bubbles {
			if b.Workspace == wsType && !b.IsWorktree {
				b.Branch = branch
				return
			}
		}
	}

	dirName := filepath.Base(normPath)
	id := fmt.Sprintf("%s-%s", wsType, strings.ToLower(dirName))
	name := dirName

	port := 0
	schema := ""
	meta := make(map[string]string)

	// Read .worktree.env if present
	envFile := filepath.Join(normPath, ".worktree.env")
	if data, err := os.ReadFile(envFile); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "SERVER_PORT=") {
				p, _ := strconv.Atoi(strings.TrimPrefix(line, "SERVER_PORT="))
				port = p
			} else if strings.HasPrefix(line, "PORT=") {
				p, _ := strconv.Atoi(strings.TrimPrefix(line, "PORT="))
				port = p
			} else if strings.HasPrefix(line, "DB_SCHEMA=") {
				schema = strings.TrimPrefix(line, "DB_SCHEMA=")
			} else if strings.HasPrefix(line, "SEED_SCHEMA=") {
				meta["seedSchema"] = strings.TrimPrefix(line, "SEED_SCHEMA=")
			}
		}
	}

	// Aditum main default
	if wsType == WorkspaceAditum && isRoot && port == 0 {
		port = 8080
		schema = "aditum"
	}

	// Brif main default
	if wsType == WorkspaceBrif && isRoot && port == 0 {
		port = 8000
	}

	// Generic workspace default port
	if port == 0 {
		if ws, ok := m.workspaces[wsType]; ok && ws.DefaultPort > 0 {
			port = ws.DefaultPort
		}
	}

	if wsType == WorkspaceAditum {
		if strings.Contains(dirName, "TAR-") {
			idx := strings.Index(dirName, "TAR-")
			name = dirName[idx:]
		}
	}

	b := &Bubble{
		ID:         id,
		Name:       name,
		Workspace:  wsType,
		Path:       normPath,
		Branch:     branch,
		Port:       port,
		DbSchema:   schema,
		Status:     StatusIdle,
		CreatedAt:  time.Now(),
		IsWorktree: !isRoot,
		Metadata:   meta,
	}

	m.applyMetadata(b)
	m.bubbles[id] = b
}

func (m *Manager) CreateBubble(req CreateBubbleRequest) (*Bubble, error) {
	status, err := NormalizeTaskStatus(req.TaskStatus)
	if err != nil {
		return nil, err
	}
	req.TaskStatus = status
	defer m.notifyChange() // deferred first, so it runs after the unlock
	m.mu.Lock()
	defer m.mu.Unlock()

	bashPath := `C:\Program Files\Git\bin\bash.exe`
	if _, err := os.Stat(bashPath); err != nil {
		bashPath = "bash.exe"
	}

	req.BranchPrefix = strings.ToLower(strings.TrimSpace(req.BranchPrefix))
	if err := checkBranchPrefix(req.BranchPrefix); err != nil {
		return nil, err
	}

	switch req.Workspace {
	case WorkspaceAditum:
		startScript := `/c/Users/Jose/bin/start-worktree.sh`
		target := prefixedTaskID(WorkspaceAditum, req.TaskID, req.BranchPrefix)
		if req.CloneBranch != "" {
			target = strings.TrimPrefix(req.CloneBranch, "origin/")
		}
		args := []string{startScript, target}

		if req.Index > 0 {
			args = append(args, strconv.Itoa(req.Index))
		}
		if req.BaseBranch != "" {
			args = append(args, strings.TrimPrefix(req.BaseBranch, "origin/"))
		}
		if req.SeedDump != "" {
			args = append(args, fmt.Sprintf("--dump=%s", req.SeedDump))
		} else {
			if !req.UseSlim {
				args = append(args, "--full")
			}
			if req.SeedSchema != "" {
				args = append(args, fmt.Sprintf("--seed=%s", req.SeedSchema))
			}
		}

		cmd := exec.Command(bashPath, args...)
		cmd.Dir = `C:\Users\Jose\Documents\Work\Aditum`
		out, err := cmd.CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("start-worktree.sh error: %w\nOutput:\n%s", err, string(out))
		}

		// Rescan to discover the newly created worktree
		m.scanGitWorktrees(WorkspaceAditum, `C:\Users\Jose\Documents\Work\Aditum`)

		// Find created bubble matching target
		var created *Bubble
		targetClean := strings.TrimPrefix(target, "origin/")
		targetSafe := strings.ReplaceAll(targetClean, "/", "-")
		taskIDClean := strings.TrimPrefix(req.TaskID, "origin/")
		taskIDSafe := strings.ReplaceAll(taskIDClean, "/", "-")
		taskSlug := strings.TrimPrefix(targetClean, "feature/")
		taskSlug = strings.TrimPrefix(taskSlug, "hotfix/")

		for _, b := range m.bubbles {
			if b.Workspace != WorkspaceAditum {
				continue
			}
			pathLower := strings.ToLower(b.Path)
			branchLower := strings.ToLower(b.Branch)
			idLower := strings.ToLower(b.ID)

			match := false
			// 1. Direct branch match
			if targetClean != "" && (branchLower == strings.ToLower(targetClean) || branchLower == strings.ToLower("feature/"+targetClean) || branchLower == strings.ToLower("hotfix/"+targetClean)) {
				match = true
			} else if taskIDClean != "" && (branchLower == strings.ToLower(taskIDClean) || branchLower == strings.ToLower("feature/"+taskIDClean) || branchLower == strings.ToLower("hotfix/"+taskIDClean)) {
				match = true
			}
			// 2. Safe path match (replacing / with -)
			if !match && targetSafe != "" && strings.Contains(pathLower, strings.ToLower(targetSafe)) {
				match = true
			}
			if !match && taskIDSafe != "" && strings.Contains(pathLower, strings.ToLower(taskIDSafe)) {
				match = true
			}
			// 3. Raw contains
			if !match && targetClean != "" && strings.Contains(pathLower, strings.ToLower(targetClean)) {
				match = true
			}
			if !match && taskIDClean != "" && strings.Contains(pathLower, strings.ToLower(taskIDClean)) {
				match = true
			}
			// 4. Slug match (e.g. TAR-368)
			if !match && taskSlug != "" && strings.Contains(pathLower, strings.ToLower(taskSlug)) {
				match = true
			}
			// 5. ID match
			if !match && targetSafe != "" && strings.Contains(idLower, strings.ToLower(targetSafe)) {
				match = true
			}
			if !match && taskIDSafe != "" && strings.Contains(idLower, strings.ToLower(taskIDSafe)) {
				match = true
			}

			if match {
				created = b
				break
			}
		}

		if created == nil {
			// Fallback: search directory from start-worktree.sh output (e.g. "Aditum-feature-TAR-368")
			for _, line := range strings.Split(string(out), "\n") {
				line = strings.TrimSpace(line)
				if strings.Contains(line, "Aditum-") {
					for _, b := range m.bubbles {
						if b.Workspace == WorkspaceAditum && strings.Contains(line, filepath.Base(b.Path)) {
							created = b
							break
						}
					}
					if created != nil {
						break
					}
				}
			}
		}

		if created != nil {
			if req.Name != "" {
				created.Name = req.Name
			}
			m.finalizeCreatedBubbleLocked(created, req)
			return created, nil
		}
		return nil, fmt.Errorf("worktree script completed but bubble could not be matched. Log:\n%s", string(out))

	case WorkspaceBrif:
		baseWS := m.workspaces[WorkspaceBrif]
		scrapperPath := filepath.Join(baseWS.BasePath, "brif-scrapper")
		baseBranch := req.BaseBranch
		if baseBranch == "" {
			baseBranch = "develop"
		}
		baseBranch = strings.TrimPrefix(baseBranch, "origin/")

		branchName := prefixedTaskID(WorkspaceBrif, req.TaskID, req.BranchPrefix)
		if req.CloneBranch != "" {
			branchName = strings.TrimPrefix(req.CloneBranch, "origin/")
		} else if !strings.HasPrefix(branchName, "feat/") && !strings.HasPrefix(branchName, "fix/") {
			branchName = "feat/" + branchName
		}

		safeDirName := strings.ReplaceAll(branchName, "/", "-")
		if req.IsWorktree {
			// Worktree mode for Brif
			targetDir := filepath.Join(`C:\Users\Jose\Documents\Work`, fmt.Sprintf("brif-scrapper-%s", safeDirName))

			cmd := exec.Command("git", "-C", scrapperPath, "worktree", "add", "-b", branchName, targetDir, fmt.Sprintf("origin/%s", baseBranch))
			out, err := cmd.CombinedOutput()
			if err != nil {
				// Retry checking out existing branch
				cmd = exec.Command("git", "-C", scrapperPath, "worktree", "add", "-B", branchName, targetDir, fmt.Sprintf("origin/%s", branchName))
				out2, err2 := cmd.CombinedOutput()
				if err2 != nil {
					cmd = exec.Command("git", "-C", scrapperPath, "worktree", "add", targetDir, branchName)
					out3, err3 := cmd.CombinedOutput()
					if err3 != nil {
						return nil, fmt.Errorf("git worktree add failed: %w (%s / %s / %s)", err, string(out), string(out2), string(out3))
					}
				}
			}

			m.scanGitWorktrees(WorkspaceBrif, scrapperPath)
			for _, b := range m.bubbles {
				if strings.EqualFold(filepath.Clean(b.Path), filepath.Clean(targetDir)) || (b.Workspace == WorkspaceBrif && strings.EqualFold(b.Branch, branchName)) {
					if req.Name != "" {
						b.Name = req.Name
					}
					m.finalizeCreatedBubbleLocked(b, req)
					return b, nil
				}
			}
		} else {
			// In-place linear mode for Brif (just checkout or create branch directly in brif-scrapper)
			cmd := exec.Command("git", "-C", scrapperPath, "checkout", "-b", branchName, fmt.Sprintf("origin/%s", baseBranch))
			if err := cmd.Run(); err != nil {
				_ = exec.Command("git", "-C", scrapperPath, "checkout", branchName).Run()
			}

			if b, ok := m.bubbles["brif-main"]; ok {
				b.Branch = branchName
				m.finalizeCreatedBubbleLocked(b, req)
				return b, nil
			}
		}

	default:
		// Generic Git workspace handler
		ws, ok := m.workspaces[req.Workspace]
		if !ok {
			for _, v := range m.workspaces {
				if v.ID == string(req.Workspace) {
					ws = v
					ok = true
					break
				}
			}
		}
		if !ok {
			return nil, fmt.Errorf("workspace no encontrado: %s", req.Workspace)
		}

		baseBranch := req.BaseBranch
		if baseBranch == "" {
			baseBranch = ws.DefaultBase
		}
		if baseBranch == "" {
			baseBranch = "main"
		}
		baseBranch = strings.TrimPrefix(baseBranch, "origin/")

		branchName := prefixedTaskID(ws.Type, req.TaskID, req.BranchPrefix)
		if req.CloneBranch != "" {
			branchName = strings.TrimPrefix(req.CloneBranch, "origin/")
		}
		if branchName == "" {
			return nil, fmt.Errorf("se requiere un identificador de tarea o rama (taskId)")
		}

		safeDirName := strings.ReplaceAll(branchName, "/", "-")
		if req.IsWorktree {
			// Ensure .worktrees directory exists inside ws.BasePath
			worktreesBase := filepath.Join(ws.BasePath, ".worktrees")
			_ = os.MkdirAll(worktreesBase, 0755)

			// Add .worktrees/ to git exclude if not present
			excludePath := filepath.Join(ws.BasePath, ".git", "info", "exclude")
			if exData, err := os.ReadFile(excludePath); err == nil {
				if !strings.Contains(string(exData), ".worktrees") {
					_ = os.WriteFile(excludePath, []byte(string(exData)+"\n.worktrees/\n"), 0644)
				}
			}

			targetDir := filepath.Join(worktreesBase, safeDirName)

			// Try git worktree add -b <branchName> <targetDir> <baseBranch>
			cmd := exec.Command("git", "-C", ws.BasePath, "worktree", "add", "-b", branchName, targetDir, baseBranch)
			out, err := cmd.CombinedOutput()
			if err != nil {
				// Retry with origin/<baseBranch> or existing branch
				cmd = exec.Command("git", "-C", ws.BasePath, "worktree", "add", "-b", branchName, targetDir, fmt.Sprintf("origin/%s", baseBranch))
				if out2, err2 := cmd.CombinedOutput(); err2 != nil {
					cmd = exec.Command("git", "-C", ws.BasePath, "worktree", "add", "-B", branchName, targetDir, fmt.Sprintf("origin/%s", branchName))
					if out3, err3 := cmd.CombinedOutput(); err3 != nil {
						cmd = exec.Command("git", "-C", ws.BasePath, "worktree", "add", targetDir, branchName)
						if out4, err4 := cmd.CombinedOutput(); err4 != nil {
							return nil, fmt.Errorf("error al crear worktree git: %v (%s | %s | %s | %s)", err, string(out), string(out2), string(out3), string(out4))
						}
					}
				}
			}

			// If custom port is requested or workspace has default port, write .worktree.env
			port := req.Port
			if port <= 0 {
				port = ws.DefaultPort
			}
			if port > 0 {
				envContent := fmt.Sprintf("PORT=%d\nSERVER_PORT=%d\n", port, port)
				_ = os.WriteFile(filepath.Join(targetDir, ".worktree.env"), []byte(envContent), 0644)
			}

			m.scanGitWorktrees(ws.Type, ws.BasePath)

			// Look up created bubble
			for _, b := range m.bubbles {
				if strings.EqualFold(filepath.Clean(b.Path), filepath.Clean(targetDir)) || (b.Workspace == req.Workspace && strings.EqualFold(b.Branch, branchName)) {
					if req.Name != "" {
						b.Name = req.Name
					}
					if port > 0 {
						b.Port = port
					}
					m.finalizeCreatedBubbleLocked(b, req)
					return b, nil
				}
			}

			return nil, fmt.Errorf("worktree creado pero no se pudo registrar la bubble en %s", targetDir)
		} else {
			// In-place linear branch checkout
			cmd := exec.Command("git", "-C", ws.BasePath, "checkout", "-b", branchName, baseBranch)
			if err := cmd.Run(); err != nil {
				_ = exec.Command("git", "-C", ws.BasePath, "checkout", branchName).Run()
			}

			rootID := fmt.Sprintf("%s-root", ws.ID)
			if b, ok := m.bubbles[rootID]; ok {
				b.Branch = branchName
				m.finalizeCreatedBubbleLocked(b, req)
				return b, nil
			}
			// If not found, rescan and return root bubble
			m.scanWorkspaceLocked(ws)
			if b, ok := m.bubbles[rootID]; ok {
				m.finalizeCreatedBubbleLocked(b, req)
				return b, nil
			}
			return nil, fmt.Errorf("rama cambiada pero no se pudo actualizar la bubble root")
		}
	}

	return nil, fmt.Errorf("error inesperado al crear bubble")
}

// resolveGitRepo finds the root Git repository directory for a bubble.
// For worktrees, it inspects the worktree's .git pointer or queries git directly.
// For multi-repo workspaces (such as Brif), it resolves the correct sub-repository.
func (m *Manager) resolveGitRepo(b *Bubble) string {
	if b == nil {
		return ""
	}

	// 1. If b.Path exists on disk, query git for the common .git directory
	if b.Path != "" {
		gitEntry := filepath.Join(b.Path, ".git")
		if info, err := os.Stat(gitEntry); err == nil {
			if !info.IsDir() {
				cmd := exec.Command("git", "-C", b.Path, "rev-parse", "--path-format=absolute", "--git-common-dir")
				if out, err := cmd.Output(); err == nil {
					commonDir := strings.TrimSpace(string(out))
					if commonDir != "" {
						mainRepo := filepath.Dir(filepath.Clean(commonDir))
						if _, err := os.Stat(filepath.Join(mainRepo, ".git")); err == nil {
							return mainRepo
						}
					}
				}
			} else {
				return b.Path
			}
		}
	}

	// 2. Multi-repo workspace resolution
	if ws, ok := m.workspaces[b.Workspace]; ok {
		// For WorkspaceBrif, default sub-repo is brif-scrapper
		if b.Workspace == WorkspaceBrif {
			scrapper := filepath.Join(ws.BasePath, "brif-scrapper")
			if _, err := os.Stat(filepath.Join(scrapper, ".git")); err == nil {
				return scrapper
			}
		}

		// Check if ws.BasePath itself is a git repository
		if _, err := os.Stat(filepath.Join(ws.BasePath, ".git")); err == nil {
			return ws.BasePath
		}

		// Check subdirectories of ws.BasePath in case worktree belongs to another sub-repo
		if entries, err := os.ReadDir(ws.BasePath); err == nil {
			for _, entry := range entries {
				if entry.IsDir() {
					subRepo := filepath.Join(ws.BasePath, entry.Name())
					if _, err := os.Stat(filepath.Join(subRepo, ".git")); err == nil {
						cmd := exec.Command("git", "-C", subRepo, "worktree", "list", "--porcelain")
						if out, err := cmd.Output(); err == nil && strings.Contains(string(out), filepath.ToSlash(b.Path)) {
							return subRepo
						}
					}
				}
			}
		}
	}

	return ""
}

func (m *Manager) DeleteBubble(id string) error {
	m.mu.Lock()

	b, ok := m.bubbles[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("bubble %s not found", id)
	}

	// 1. Stop dev server if running
	if cmd, ok := m.devCmds[id]; ok && cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		delete(m.devCmds, id)
	}

	workspace := b.Workspace
	isWorktree := b.IsWorktree
	bubblePath := b.Path
	branch := b.Branch
	repoPath := m.resolveGitRepo(b)

	// Remove from in-memory bubbles and metadata maps immediately under lock
	delete(m.bubbles, id)
	delete(m.metadata, id)
	_ = m.saveMetadataLocked()
	m.mu.Unlock()
	// Notify now: the worktree cleanup below can take up to 20 s and the bubble is already gone.
	m.notifyChange()

	bashPath := `C:\Program Files\Git\bin\bash.exe`
	if _, err := os.Stat(bashPath); err != nil {
		bashPath = "bash.exe"
	}

	if workspace == WorkspaceAditum && isWorktree {
		// Use remove-worktree.sh with timeout
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		removeScript := `/c/Users/Jose/bin/remove-worktree.sh`
		target := filepath.ToSlash(bubblePath)
		if target == "" {
			target = branch
		}
		cmd := exec.CommandContext(ctx, bashPath, removeScript, target, "--force")
		cmd.Dir = `C:\Users\Jose\Documents\Work\Aditum`
		out, err := cmd.CombinedOutput()
		if err != nil {
			log.Printf("[DeleteBubble] Aditum remove-worktree warning: %v (%s)", err, string(out))
		}
	} else if isWorktree {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		if repoPath != "" {
			cmd := exec.CommandContext(ctx, "git", "-C", repoPath, "worktree", "remove", "--force", bubblePath)
			_ = cmd.Run()
			_ = exec.CommandContext(ctx, "git", "-C", repoPath, "worktree", "prune").Run()
		} else {
			cmd := exec.CommandContext(ctx, "git", "worktree", "remove", "--force", bubblePath)
			_ = cmd.Run()
		}

		if _, err := os.Stat(bubblePath); err == nil {
			if err := os.RemoveAll(bubblePath); err != nil {
				// Retry once after brief pause in case a closing process released file handle
				time.Sleep(250 * time.Millisecond)
				_ = os.RemoveAll(bubblePath)
			}
		}
	}

	return nil
}

func (m *Manager) StartDevServer(id string) (int, error) {
	defer m.notifyChange() // deferred first, so it runs after the unlock
	m.mu.Lock()
	defer m.mu.Unlock()

	b, ok := m.bubbles[id]
	if !ok {
		return 0, fmt.Errorf("bubble %s not found", id)
	}

	if b.DevRunning {
		return b.DevPid, nil
	}

	var cmd *exec.Cmd

	switch b.Workspace {
	case WorkspaceAditum:
		startBackend := filepath.Join(b.Path, "scripts", "start-backend.sh")
		if _, err := os.Stat(startBackend); err == nil {
			bashPath := `C:\Program Files\Git\bin\bash.exe`
			cmd = exec.Command(bashPath, "./scripts/start-backend.sh")
			cmd.Dir = b.Path
		} else {
			// Fallback maven spring-boot:run
			cmd = exec.Command("cmd", "/c", ".\\mvnw.cmd", "spring-boot:run", "-Dmaven.test.skip=true")
			cmd.Dir = b.Path
		}

	case WorkspaceBrif:
		targetDir := b.Path
		if _, err := os.Stat(filepath.Join(b.Path, "brif-scrapper", "manage.py")); err == nil {
			targetDir = filepath.Join(b.Path, "brif-scrapper")
		}

		pyPath := filepath.Join(targetDir, "venv", "Scripts", "python.exe")
		if _, err := os.Stat(pyPath); err == nil {
			cmd = exec.Command(pyPath, "manage.py", "runserver", "0.0.0.0:8000")
			cmd.Dir = targetDir
		} else {
			cmd = exec.Command("python", "manage.py", "runserver", "0.0.0.0:8000")
			cmd.Dir = targetDir
		}

	default:
		ws, ok := m.workspaces[b.Workspace]
		if ok && strings.TrimSpace(ws.DevCommand) != "" {
			devCmd := strings.TrimSpace(ws.DevCommand)
			if runtime.GOOS == "windows" {
				cmd = exec.Command("cmd", "/c", devCmd)
			} else {
				cmd = exec.Command("sh", "-c", devCmd)
			}
			cmd.Dir = b.Path
			cmd.Env = os.Environ()
			if b.Port > 0 {
				cmd.Env = append(cmd.Env, fmt.Sprintf("PORT=%d", b.Port), fmt.Sprintf("SERVER_PORT=%d", b.Port))
			}
		} else {
			return 0, fmt.Errorf("no hay comando de desarrollo configurado para este workspace")
		}
	}

	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("failed to start dev server: %w", err)
	}

	b.DevRunning = true
	b.DevPid = cmd.Process.Pid
	m.devCmds[id] = cmd

	go func() {
		_ = cmd.Wait()
		m.mu.Lock()
		b.DevRunning = false
		b.DevPid = 0
		delete(m.devCmds, id)
		m.mu.Unlock()
		m.notifyChange()
	}()

	return b.DevPid, nil
}

func (m *Manager) StopDevServer(id string) error {
	defer m.notifyChange() // deferred first, so it runs after the unlock
	m.mu.Lock()
	defer m.mu.Unlock()

	b, ok := m.bubbles[id]
	if !ok {
		return fmt.Errorf("bubble %s not found", id)
	}

	cmd, ok := m.devCmds[id]
	if !ok || cmd == nil || cmd.Process == nil {
		b.DevRunning = false
		b.DevPid = 0
		return nil
	}

	// Taskkill tree on Windows
	killCmd := exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(cmd.Process.Pid))
	_ = killCmd.Run()
	_ = cmd.Process.Kill()

	b.DevRunning = false
	b.DevPid = 0
	delete(m.devCmds, id)
	return nil
}

func (m *Manager) SetDevRunning(id string, running bool, pid int) {
	defer m.notifyChange() // deferred first, so it runs after the unlock
	m.mu.Lock()
	defer m.mu.Unlock()
	if b, ok := m.bubbles[id]; ok && b != nil {
		b.DevRunning = running
		b.DevPid = pid
	}
}

func (m *Manager) finalizeCreatedBubbleLocked(b *Bubble, req CreateBubbleRequest) {
	if b == nil {
		return
	}

	if req.Priority != "" {
		meta := m.metadata[b.ID]
		meta.Priority = req.Priority
		m.metadata[b.ID] = meta
		b.Priority = req.Priority
		_ = m.saveMetadataLocked()
	}

	if req.TaskStatus != "" {
		meta := m.metadata[b.ID]
		meta.TaskStatus = req.TaskStatus
		m.metadata[b.ID] = meta
		b.TaskStatus = req.TaskStatus
		_ = m.saveMetadataLocked()
	}

	writeTaskBriefing(b, req)
}

func writeTaskBriefing(b *Bubble, req CreateBubbleRequest) {
	if b == nil || b.Path == "" {
		return
	}
	// Only write if there is a task description, requirements, or explicit priority
	if strings.TrimSpace(req.TaskDescription) == "" && len(req.Requirements) == 0 && req.Priority == "" {
		return
	}

	var sb strings.Builder
	sb.WriteString(taskBriefingHeader(b, req.TaskID))

	if strings.TrimSpace(req.TaskDescription) != "" {
		sb.WriteString("\n## Objetivo\n")
		sb.WriteString(strings.TrimSpace(req.TaskDescription))
		sb.WriteString("\n")
	}

	if len(req.Requirements) > 0 {
		sb.WriteString("\n## Requerimientos\n")
		for _, reqItem := range req.Requirements {
			reqClean := strings.TrimSpace(reqItem)
			if reqClean != "" {
				sb.WriteString(fmt.Sprintf("- [ ] %s\n", reqClean))
			}
		}
	}

	taskFilePath := filepath.Join(b.Path, "TASK.md")
	_ = os.WriteFile(taskFilePath, []byte(sb.String()), 0644)

	// Ensure TASK.md is excluded from Git (.git/info/exclude)
	excludeFileFromGit(b.Path, "TASK.md")
}

// taskBriefingHeader is the title and data block that opens a TASK.md. fallbackTitle names it when
// the bubble has no name.
func taskBriefingHeader(b *Bubble, fallbackTitle string) string {
	var sb strings.Builder
	title := b.Name
	if title == "" {
		title = fallbackTitle
	}
	sb.WriteString(fmt.Sprintf("# Tarea: %s\n\n", title))
	sb.WriteString(fmt.Sprintf("- **ID Bubble:** `%s`\n", b.ID))
	if b.Priority != "" {
		sb.WriteString(fmt.Sprintf("- **Prioridad:** %s\n", b.Priority))
	}
	if b.TaskStatus != "" {
		sb.WriteString(fmt.Sprintf("- **Estado:** %s\n", b.TaskStatus))
	}
	if b.Branch != "" {
		sb.WriteString(fmt.Sprintf("- **Rama:** `%s`\n", b.Branch))
	}
	sb.WriteString(fmt.Sprintf("- **Workspace:** %s\n", strings.ToUpper(string(b.Workspace))))
	sb.WriteString(fmt.Sprintf("- **Fecha de creación:** %s\n", time.Now().Format("2006-01-02 15:04:05")))
	return sb.String()
}

func excludeFileFromGit(worktreePath, pattern string) {
	gitPath := filepath.Join(worktreePath, ".git")
	fi, err := os.Stat(gitPath)
	if err != nil {
		return
	}

	var excludePaths []string

	if fi.IsDir() {
		// Standard Git repository
		excludePaths = append(excludePaths, filepath.Join(gitPath, "info", "exclude"))
	} else {
		// Worktree .git file containing "gitdir: <path>"
		data, err := os.ReadFile(gitPath)
		if err == nil {
			content := strings.TrimSpace(string(data))
			if strings.HasPrefix(content, "gitdir:") {
				targetGitDir := strings.TrimSpace(strings.TrimPrefix(content, "gitdir:"))
				targetGitDir = filepath.Clean(targetGitDir)

				// 1. Worktree's own exclude: <targetGitDir>/info/exclude
				excludePaths = append(excludePaths, filepath.Join(targetGitDir, "info", "exclude"))

				// 2. Main repository's exclude: <targetGitDir>/../../info/exclude
				mainRepoGitDir := filepath.Clean(filepath.Join(targetGitDir, "..", ".."))
				excludePaths = append(excludePaths, filepath.Join(mainRepoGitDir, "info", "exclude"))
			}
		}
	}

	for _, ep := range excludePaths {
		_ = appendPatternIfMissing(ep, pattern)
	}
}

func appendPatternIfMissing(filePath, pattern string) error {
	dir := filepath.Dir(filePath)
	_ = os.MkdirAll(dir, 0755)

	data, err := os.ReadFile(filePath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	content := string(data)
	lines := strings.Split(content, "\n")
	for _, line := range lines {
		if strings.TrimSpace(line) == pattern {
			return nil // Already present
		}
	}

	var newContent strings.Builder
	newContent.WriteString(content)
	if len(content) > 0 && !strings.HasSuffix(content, "\n") {
		newContent.WriteString("\n")
	}
	newContent.WriteString(pattern)
	newContent.WriteString("\n")

	return os.WriteFile(filePath, []byte(newContent.String()), 0644)
}


