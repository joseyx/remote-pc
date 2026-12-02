package notes

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// trashDir is where Delete moves the files, inside the notes directory.
const trashDir = ".papelera"

// Input is a new note.
type Input struct {
	Title string
	Body  string
	Tags  []string
}

// Patch changes some fields of a note; nil fields keep their value.
type Patch struct {
	Title *string
	Body  *string
	Tags  *[]string
}

// Manager reads and writes the notes directory. The daemon is the only writer (MCP tools go
// through its API), so a mutex is enough; baseHash detects edits made from another window.
type Manager struct {
	mu  sync.Mutex
	dir string
	now func() time.Time

	// onChange is notified after every saved change, outside the lock. It must not block.
	onChange atomic.Pointer[func()]
}

// NewManager uses dir as the notes directory and creates it when missing.
func NewManager(dir string) (*Manager, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("no se pudo crear la carpeta de notas %s: %w", dir, err)
	}
	return &Manager{dir: dir, now: time.Now}, nil
}

// Dir is the notes directory.
func (m *Manager) Dir() string { return m.dir }

// SetOnChange registers fn to run after every change.
func (m *Manager) SetOnChange(fn func()) { m.onChange.Store(&fn) }

func (m *Manager) changed() {
	if fn := m.onChange.Load(); fn != nil && *fn != nil {
		(*fn)()
	}
}

func (m *Manager) pathOf(id string) string { return filepath.Join(m.dir, id+".md") }

// loadAllLocked reads every note file. A file that cannot be read is skipped and logged.
func (m *Manager) loadAllLocked() ([]Note, error) {
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return nil, fmt.Errorf("no se pudo leer la carpeta de notas: %w", err)
	}
	out := make([]Note, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		id := strings.TrimSuffix(name, ".md")
		if e.IsDir() || !strings.HasSuffix(name, ".md") || !ValidID(id) {
			continue
		}
		n, err := m.readLocked(id)
		if err != nil {
			log.Printf("[notes] se omite %s: %v", name, err)
			continue
		}
		out = append(out, n)
	}
	return out, nil
}

func (m *Manager) readLocked(id string) (Note, error) {
	if !ValidID(id) {
		return Note{}, ErrNotFound
	}
	p := m.pathOf(id)
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return Note{}, ErrNotFound
		}
		return Note{}, fmt.Errorf("no se pudo leer la nota %s: %w", id, err)
	}
	modTime := m.now()
	if fi, err := os.Stat(p); err == nil {
		modTime = fi.ModTime()
	}
	n := parse(id, data, modTime)
	n.Path = p
	return n, nil
}

func (m *Manager) writeLocked(n Note) (Note, error) {
	data := render(n)
	p := m.pathOf(n.ID)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return Note{}, fmt.Errorf("no se pudo escribir la nota: %w", err)
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return Note{}, fmt.Errorf("no se pudo guardar la nota: %w", err)
	}
	// Return the note exactly as a later read will see it (same body normalization and hash).
	saved := parse(n.ID, data, n.Updated)
	saved.Path = p
	return saved, nil
}

// List returns the notes that contain every word of query and carry tag (both optional), the most
// recently updated first, plus the tags of all the notes with their counts.
func (m *Manager) List(query, tag string) ([]Summary, []TagCount, error) {
	m.mu.Lock()
	all, err := m.loadAllLocked()
	m.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	words := strings.Fields(fold(query))
	tag = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(tag), "#"))
	out := make([]Summary, 0, len(all))
	for _, n := range all {
		if (tag == "" || hasTag(n, tag)) && n.matches(words) {
			out = append(out, n.summary())
		}
	}
	sortSummaries(out)
	return out, countTags(all), nil
}

// Get returns a note by id.
func (m *Manager) Get(id string) (Note, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readLocked(id)
}

// FindByTitle returns the note whose title is title, ignoring case and accents.
func (m *Manager) FindByTitle(title string) (Note, bool, error) {
	want := fold(CleanTitle(title))
	m.mu.Lock()
	defer m.mu.Unlock()
	all, err := m.loadAllLocked()
	if err != nil {
		return Note{}, false, err
	}
	for _, n := range all {
		if fold(n.Title) == want {
			return n, true, nil
		}
	}
	return Note{}, false, nil
}

// Create saves a new note. Its id derives from the title, with "-2", "-3"... when taken.
func (m *Manager) Create(in Input) (Note, error) {
	title := CleanTitle(in.Title)
	if err := validateTitle(title); err != nil {
		return Note{}, err
	}
	if err := validateBody(in.Body); err != nil {
		return Note{}, err
	}
	tags, err := NormalizeTags(in.Tags)
	if err != nil {
		return Note{}, err
	}

	m.mu.Lock()
	base := slug(title)
	id := base
	for i := 2; ; i++ {
		if _, err := os.Stat(m.pathOf(id)); os.IsNotExist(err) {
			break
		}
		id = base + "-" + strconv.Itoa(i)
	}
	now := m.now().Truncate(time.Second)
	n, err := m.writeLocked(Note{ID: id, Title: title, Tags: tags, Body: in.Body, Created: now, Updated: now})
	m.mu.Unlock()
	if err != nil {
		return Note{}, err
	}
	m.changed()
	return n, nil
}

// Update applies patch to a note. With a non-empty baseHash that no longer matches the file,
// nothing is written: it returns ErrConflict and the current note.
func (m *Manager) Update(id, baseHash string, patch Patch) (Note, error) {
	m.mu.Lock()
	cur, err := m.readLocked(id)
	if err != nil {
		m.mu.Unlock()
		return Note{}, err
	}
	if baseHash != "" && baseHash != cur.Hash {
		m.mu.Unlock()
		return cur, ErrConflict
	}
	next := cur
	if patch.Title != nil {
		next.Title = CleanTitle(*patch.Title)
		if err := validateTitle(next.Title); err != nil {
			m.mu.Unlock()
			return Note{}, err
		}
	}
	if patch.Body != nil {
		if err := validateBody(*patch.Body); err != nil {
			m.mu.Unlock()
			return Note{}, err
		}
		next.Body = *patch.Body
	}
	if patch.Tags != nil {
		tags, err := NormalizeTags(*patch.Tags)
		if err != nil {
			m.mu.Unlock()
			return Note{}, err
		}
		next.Tags = tags
	}
	next.Updated = m.now().Truncate(time.Second)
	saved, err := m.writeLocked(next)
	m.mu.Unlock()
	if err != nil {
		return Note{}, err
	}
	m.changed()
	return saved, nil
}

// Append adds text at the end of a note, after a blank line, and adds the tags it does not have
// yet. It needs no baseHash: it never drops what the note already says.
func (m *Manager) Append(id, text string, tags []string) (Note, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" {
		return Note{}, invalid("no hay texto que agregar")
	}
	extra, err := NormalizeTags(tags)
	if err != nil {
		return Note{}, err
	}

	m.mu.Lock()
	cur, err := m.readLocked(id)
	if err != nil {
		m.mu.Unlock()
		return Note{}, err
	}
	next := cur
	if body := strings.TrimRight(cur.Body, " \t\n"); body != "" {
		next.Body = body + "\n\n" + text + "\n"
	} else {
		next.Body = text + "\n"
	}
	if err := validateBody(next.Body); err != nil {
		m.mu.Unlock()
		return Note{}, err
	}
	if merged, err := NormalizeTags(append(append([]string{}, cur.Tags...), extra...)); err == nil {
		next.Tags = merged
	} else {
		m.mu.Unlock()
		return Note{}, err
	}
	next.Updated = m.now().Truncate(time.Second)
	saved, err := m.writeLocked(next)
	m.mu.Unlock()
	if err != nil {
		return Note{}, err
	}
	m.changed()
	return saved, nil
}

// Delete moves a note to the .papelera folder, so it can be recovered by hand.
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	if _, err := m.readLocked(id); err != nil {
		m.mu.Unlock()
		return err
	}
	trash := filepath.Join(m.dir, trashDir)
	if err := os.MkdirAll(trash, 0700); err != nil {
		m.mu.Unlock()
		return fmt.Errorf("no se pudo crear la papelera: %w", err)
	}
	dest := filepath.Join(trash, id+"-"+m.now().Format("20060102-150405")+".md")
	err := os.Rename(m.pathOf(id), dest)
	m.mu.Unlock()
	if err != nil {
		return fmt.Errorf("no se pudo mover la nota a la papelera: %w", err)
	}
	m.changed()
	return nil
}
