package bubble

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orbit/internal/taskdoc"
)

// newTaskDocManager returns a manager with one bubble (no Git) whose folder is a temp dir.
func newTaskDocManager(t *testing.T) (*Manager, string) {
	t.Helper()
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	wsDir := filepath.Join(tmp, "ws")
	bubbleDir := filepath.Join(tmp, "ws-feature-PRJ-7")
	for _, d := range []string{dataDir, wsDir, bubbleDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A seeded workspaces.json keeps NewManager from registering (and scanning) the default workspaces.
	seed, _ := json.Marshal([]WorkspaceInfo{{ID: "demo", Name: "Demo", Type: "demo", BasePath: wsDir, DefaultBase: "main"}})
	if err := os.WriteFile(filepath.Join(dataDir, "workspaces.json"), seed, 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewManager(dataDir)
	m.mu.Lock()
	m.bubbles["demo-feature-prj-7"] = &Bubble{ID: "demo-feature-prj-7", Name: "PRJ-7", Workspace: "demo",
		Path: bubbleDir, Branch: "feature/PRJ-7", Priority: "P1", IsWorktree: true}
	m.mu.Unlock()
	return m, bubbleDir
}

func TestReadTaskDocMissing(t *testing.T) {
	m, _ := newTaskDocManager(t)
	doc, err := m.ReadTaskDoc("demo-feature-prj-7")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Exists || doc.Content != "" || doc.Hash != taskdoc.Hash("") || doc.UpdatedAt != nil {
		t.Errorf("missing TASK.md: %+v", doc)
	}
	if _, err := m.ReadTaskDoc("nope"); !errors.Is(err, ErrBubbleNotFound) {
		t.Errorf("unknown bubble err = %v", err)
	}
}

func TestEditTaskDocCreatesItWithTheBubbleHeader(t *testing.T) {
	m, dir := newTaskDocManager(t)
	doc, err := m.EditTaskDoc("demo-feature-prj-7", taskdoc.Hash(""), func(cur string) (string, error) {
		return taskdoc.ReplaceSection(cur, taskdoc.SectionDescription, "Hacer X")
	})
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Exists || doc.UpdatedAt == nil {
		t.Fatalf("doc after create: %+v", doc)
	}
	for _, want := range []string{"# Tarea: PRJ-7", "`feature/PRJ-7`", "**Prioridad:** P1", "## Descripción\n\nHacer X"} {
		if !strings.Contains(doc.Content, want) {
			t.Errorf("TASK.md lacks %q:\n%s", want, doc.Content)
		}
	}
	onDisk, _ := os.ReadFile(filepath.Join(dir, TaskDocFile))
	if string(onDisk) != doc.Content || doc.Hash != taskdoc.Hash(doc.Content) {
		t.Error("returned doc does not match the file")
	}
	leftovers, _ := filepath.Glob(filepath.Join(dir, ".TASK-*"))
	if len(leftovers) != 0 {
		t.Errorf("temporary files left behind: %v", leftovers)
	}
}

func TestEditTaskDocRejectsAStaleVersion(t *testing.T) {
	m, dir := newTaskDocManager(t)
	path := filepath.Join(dir, TaskDocFile)
	if err := os.WriteFile(path, []byte("# Tarea: PRJ-7\n\n- [ ] uno\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	read, _ := m.ReadTaskDoc("demo-feature-prj-7")
	if read.Checkboxes != 1 {
		t.Errorf("Checkboxes = %d, want 1", read.Checkboxes)
	}

	// The agent in the bubble edits the file after the page read it.
	if err := os.WriteFile(path, []byte("# Tarea: PRJ-7\n\n- [ ] uno\n- [ ] dos\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	called := false
	doc, err := m.EditTaskDoc("demo-feature-prj-7", read.Hash, func(cur string) (string, error) {
		called = true
		return cur, nil
	})
	if !errors.Is(err, ErrTaskDocConflict) || called {
		t.Fatalf("err = %v, edit called = %v; want a conflict without editing", err, called)
	}
	if !strings.Contains(doc.Content, "- [ ] dos") {
		t.Errorf("the conflict must return the current version, got %q", doc.Content)
	}

	// With the fresh version the edit goes through.
	doc, err = m.EditTaskDoc("demo-feature-prj-7", doc.Hash, func(cur string) (string, error) {
		return taskdoc.ToggleCheckbox(cur, 1, true)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc.Content, "- [x] dos") {
		t.Errorf("toggle not saved: %q", doc.Content)
	}
}

func TestEditTaskDocErrorsWriteNothing(t *testing.T) {
	m, dir := newTaskDocManager(t)
	_, err := m.EditTaskDoc("demo-feature-prj-7", "", func(string) (string, error) {
		return "", taskdoc.ErrCheckboxNotFound
	})
	if !errors.Is(err, taskdoc.ErrCheckboxNotFound) {
		t.Errorf("err = %v", err)
	}
	_, err = m.EditTaskDoc("demo-feature-prj-7", "", func(string) (string, error) {
		return strings.Repeat("a", taskdoc.MaxSize+1), nil
	})
	if !errors.Is(err, taskdoc.ErrTooLarge) {
		t.Errorf("err = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, TaskDocFile)); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("TASK.md must not exist after failed edits (stat err %v)", statErr)
	}
}

// A bubble without a folder must not read or write a TASK.md relative to Orbit's own directory.
func TestTaskDocOfABubbleWithoutFolder(t *testing.T) {
	m, _ := newTaskDocManager(t)
	m.mu.Lock()
	m.bubbles["demo-sin-carpeta"] = &Bubble{ID: "demo-sin-carpeta", Name: "X", Workspace: "demo"}
	m.mu.Unlock()
	if _, err := m.ReadTaskDoc("demo-sin-carpeta"); !errors.Is(err, ErrBubbleNoFolder) {
		t.Errorf("ReadTaskDoc err = %v", err)
	}
	if _, err := m.EditTaskDoc("demo-sin-carpeta", "", func(c string) (string, error) { return c, nil }); !errors.Is(err, ErrBubbleNoFolder) {
		t.Errorf("EditTaskDoc err = %v", err)
	}
}
