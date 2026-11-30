package project

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// StoreFile is the file in the data directory that holds every project.
	StoreFile    = "projects.json"
	storeVersion = 1
)

var (
	ErrNotFound     = errors.New("proyecto no encontrado")
	ErrExists       = errors.New("ya existe un proyecto con ese ID")
	ErrTaskNotFound = errors.New("tarea no encontrada en el proyecto")
)

type storeState struct {
	Version  int       `json:"version"`
	Projects []Project `json:"projects"`
}

// Manager keeps the projects in memory and persists every change to projects.json atomically. It
// is safe for concurrent use.
type Manager struct {
	mu       sync.RWMutex
	path     string
	projects []Project // sorted by name, then ID

	// onChange is notified after every saved change, outside the lock. It must not block.
	onChange atomic.Pointer[func()]
}

// NewManager opens dataDir/projects.json, or starts empty when it does not exist yet. A file that
// cannot be read or parsed is an error (and is never overwritten).
func NewManager(dataDir string) (*Manager, error) {
	m := &Manager{path: filepath.Join(dataDir, StoreFile)}
	data, err := os.ReadFile(m.path)
	if err != nil {
		if os.IsNotExist(err) {
			return m, nil
		}
		return nil, fmt.Errorf("no se pudo leer %s: %w", m.path, err)
	}
	var st storeState
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("%s está corrupto: %w", m.path, err)
	}
	m.projects = st.Projects
	sortProjects(m.projects)
	return m, nil
}

// SetOnChange registers the callback notified after a change is saved.
func (m *Manager) SetOnChange(fn func()) {
	m.onChange.Store(&fn)
}

func (m *Manager) notifyChange() {
	if fn := m.onChange.Load(); fn != nil {
		(*fn)()
	}
}

// List returns a copy of every project.
func (m *Manager) List() []Project {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Project, len(m.projects))
	for i, p := range m.projects {
		out[i] = p.clone()
	}
	return out
}

// Get returns a copy of a project.
func (m *Manager) Get(id string) (Project, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if i := m.indexLocked(id); i >= 0 {
		return m.projects[i].clone(), true
	}
	return Project{}, false
}

// Create adds a new project from def. Without an ID, it is derived from the name.
func (m *Manager) Create(def Definition, now time.Time) (Project, error) {
	if strings.TrimSpace(def.ID) == "" {
		def.ID = Slugify(def.Name)
	}
	m.mu.Lock()
	if m.indexLocked(def.ID) >= 0 {
		m.mu.Unlock()
		return Project{}, ErrExists
	}
	p, err := buildProject(def, nil, now)
	if err != nil {
		m.mu.Unlock()
		return Project{}, err
	}
	next := append(m.cloneAllLocked(), p)
	err = m.commitLocked(next)
	m.mu.Unlock()
	if err != nil {
		return Project{}, err
	}
	m.notifyChange()
	return p.clone(), nil
}

// Replace swaps the definition of project id for def (an import). Tasks that already existed keep
// their wait and notes unless def sets them, and their status when def leaves it empty.
func (m *Manager) Replace(id string, def Definition, now time.Time) (Project, error) {
	if def.ID != "" && !strings.EqualFold(strings.TrimSpace(def.ID), id) {
		return Project{}, invalid("el ID del cuerpo (%s) no coincide con el de la ruta (%s)", def.ID, id)
	}
	m.mu.Lock()
	i := m.indexLocked(id)
	if i < 0 {
		m.mu.Unlock()
		return Project{}, ErrNotFound
	}
	old := m.projects[i]
	def.ID = old.ID
	p, err := buildProject(def, &old, now)
	if err != nil {
		m.mu.Unlock()
		return Project{}, err
	}
	next := m.cloneAllLocked()
	next[i] = p
	err = m.commitLocked(next)
	m.mu.Unlock()
	if err != nil {
		return Project{}, err
	}
	m.notifyChange()
	return p.clone(), nil
}

// Delete removes a project.
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	i := m.indexLocked(id)
	if i < 0 {
		m.mu.Unlock()
		return ErrNotFound
	}
	next := m.cloneAllLocked()
	next = append(next[:i], next[i+1:]...)
	err := m.commitLocked(next)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	m.notifyChange()
	return nil
}

// PatchTask applies a partial update to the task with that key (or external ID).
func (m *Manager) PatchTask(id, ref string, patch TaskPatch, now time.Time) (Project, error) {
	return m.update(id, func(p *Project) error {
		ti := p.taskIndex(ref)
		if ti < 0 {
			return ErrTaskNotFound
		}
		t, err := applyPatch(p.Tasks[ti], patch)
		if err != nil {
			return err
		}
		if !t.sameContent(p.Tasks[ti]) {
			t.UpdatedAt = now
			p.Tasks[ti] = t
			p.UpdatedAt = now
		}
		return checkProject(*p)
	})
}

// Sync applies the statuses reported by the bridge agent. Each item is resolved on its own: the
// valid ones are applied even when others are invalid or unknown. LastSyncAt is set in any case.
func (m *Manager) Sync(id string, items []SyncItem, now time.Time) (Project, []SyncResult, error) {
	results := make([]SyncResult, 0, len(items))
	p, err := m.update(id, func(p *Project) error {
		for _, it := range items {
			res := p.applySyncItem(it, now)
			results = append(results, res)
		}
		t := now
		p.LastSyncAt = &t
		return nil
	})
	if err != nil {
		return Project{}, nil, err
	}
	return p, results, nil
}

// update runs fn on a copy of project id and saves the result.
func (m *Manager) update(id string, fn func(p *Project) error) (Project, error) {
	m.mu.Lock()
	i := m.indexLocked(id)
	if i < 0 {
		m.mu.Unlock()
		return Project{}, ErrNotFound
	}
	next := m.cloneAllLocked()
	if err := fn(&next[i]); err != nil {
		m.mu.Unlock()
		return Project{}, err
	}
	p := next[i]
	err := m.commitLocked(next)
	m.mu.Unlock()
	if err != nil {
		return Project{}, err
	}
	m.notifyChange()
	return p.clone(), nil
}

func (m *Manager) indexLocked(id string) int {
	id = strings.TrimSpace(id)
	for i, p := range m.projects {
		if strings.EqualFold(p.ID, id) {
			return i
		}
	}
	return -1
}

func (m *Manager) cloneAllLocked() []Project {
	out := make([]Project, len(m.projects))
	for i, p := range m.projects {
		out[i] = p.clone()
	}
	return out
}

// commitLocked writes next to disk and, only if that worked, makes it the current state.
func (m *Manager) commitLocked(next []Project) error {
	sortProjects(next)
	data, err := json.MarshalIndent(storeState{Version: storeVersion, Projects: next}, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(m.path, data); err != nil {
		return err
	}
	m.projects = next
	return nil
}

func sortProjects(ps []Project) {
	sort.SliceStable(ps, func(i, j int) bool {
		a, b := strings.ToLower(ps[i].Name), strings.ToLower(ps[j].Name)
		if a != b {
			return a < b
		}
		return ps[i].ID < ps[j].ID
	})
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("no se pudo crear el directorio de %s: %w", path, err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return fmt.Errorf("no se pudo escribir %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("no se pudo reemplazar %s: %w", path, err)
	}
	return nil
}
