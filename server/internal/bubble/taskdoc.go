package bubble

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"orbit/internal/taskdoc"
)

// TaskDocFile is the task sheet of a bubble: Markdown in the worktree root, excluded from Git, read
// by the Cockpit's "Tarea" tab and by the agent working in the bubble.
const TaskDocFile = "TASK.md"

var (
	ErrBubbleNotFound  = errors.New("bubble no encontrada")
	ErrBubbleNoFolder  = errors.New("la bubble no tiene carpeta: no puede tener TASK.md")
	ErrTaskDocConflict = errors.New("TASK.md cambió desde que lo abriste: recárgalo antes de guardar")
)

// TaskDoc is a bubble's TASK.md as the API returns it.
type TaskDoc struct {
	BubbleID   string     `json:"bubbleId"`
	Path       string     `json:"path"`
	Content    string     `json:"content"`
	Hash       string     `json:"hash"` // version to send back as baseHash when saving
	Exists     bool       `json:"exists"`
	UpdatedAt  *time.Time `json:"updatedAt,omitempty"`
	Checkboxes int        `json:"checkboxes"` // task-list checkboxes in the file
	Checked    int        `json:"checked"`    // how many of them are checked
}

// bubbleCopy returns a copy of the bubble taken under the lock.
func (m *Manager) bubbleCopy(id string) (Bubble, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	b, ok := m.bubbles[id]
	if !ok || b == nil {
		return Bubble{}, false
	}
	return *b, true
}

// ReadTaskDoc returns the bubble's TASK.md; Exists is false (and Content empty) when it has none.
func (m *Manager) ReadTaskDoc(id string) (TaskDoc, error) {
	b, ok := m.bubbleCopy(id)
	if !ok {
		return TaskDoc{}, ErrBubbleNotFound
	}
	if b.Path == "" {
		return TaskDoc{BubbleID: b.ID}, ErrBubbleNoFolder // never read Orbit's own working directory
	}
	return readTaskDoc(&b)
}

func readTaskDoc(b *Bubble) (TaskDoc, error) {
	path := filepath.Join(b.Path, TaskDocFile)
	doc := TaskDoc{BubbleID: b.ID, Path: path, Hash: taskdoc.Hash("")}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return doc, nil
	}
	if err != nil {
		return doc, err
	}
	doc.Content = string(data)
	doc.Exists = true
	doc.Hash = taskdoc.Hash(doc.Content)
	doc.Checkboxes, doc.Checked = taskdoc.CheckboxStats(doc.Content)
	if fi, err := os.Stat(path); err == nil {
		mt := fi.ModTime()
		doc.UpdatedAt = &mt
	}
	return doc, nil
}

// EditTaskDoc applies edit to the bubble's current TASK.md and saves the result. A bubble without
// one starts from a header with its data (title, branch, workspace). baseHash, when not empty,
// must be the Hash of the version the caller read: otherwise nothing is written and the current
// version comes back with ErrTaskDocConflict.
func (m *Manager) EditTaskDoc(id, baseHash string, edit func(current string) (string, error)) (TaskDoc, error) {
	b, ok := m.bubbleCopy(id)
	if !ok {
		return TaskDoc{}, ErrBubbleNotFound
	}
	if b.Path == "" {
		return TaskDoc{BubbleID: b.ID}, ErrBubbleNoFolder
	}

	m.taskDocMu.Lock()
	defer m.taskDocMu.Unlock()

	cur, err := readTaskDoc(&b)
	if err != nil {
		return cur, err
	}
	if baseHash != "" && baseHash != cur.Hash {
		return cur, ErrTaskDocConflict
	}
	base := cur.Content
	if !cur.Exists {
		base = taskBriefingHeader(&b, b.ID)
	}
	next, err := edit(base)
	if err != nil {
		return cur, err
	}
	if len(next) > taskdoc.MaxSize {
		return cur, taskdoc.ErrTooLarge
	}
	if err := writeFileAtomic(cur.Path, []byte(next)); err != nil {
		return cur, err
	}
	excludeFileFromGit(b.Path, TaskDocFile)
	return readTaskDoc(&b)
}

// writeFileAtomic replaces path through a temporary file in the same folder, so a reader (the agent
// in the bubble) never sees a half-written file.
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".TASK-*.md.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	_ = os.Chmod(tmpName, 0o644) // CreateTemp makes it 0600; TASK.md was always 0644
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}
