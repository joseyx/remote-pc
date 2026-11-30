package githubprs

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const storeVersion = 1

// PR is a pull request whose head branch is a bubble's branch.
type PR struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	State   string `json:"state"` // OPEN | MERGED | CLOSED
	IsDraft bool   `json:"isDraft"`
	BaseRef string `json:"baseRef"`
	URL     string `json:"url,omitempty"` // only https://github.com/... links are kept
	// ReviewDecision is APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED or empty (no review rules).
	ReviewDecision string     `json:"reviewDecision,omitempty"`
	MergedAt       *time.Time `json:"mergedAt,omitempty"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

// BubblePRs are the PRs found for one bubble, newest first.
type BubblePRs struct {
	Workspace string `json:"workspace,omitempty"`
	Repo      string `json:"repo"`
	Branch    string `json:"branch"`
	PRs       []PR   `json:"prs"`
}

// Report is what GET /api/github/prs returns (and what the MCP tool reads).
type Report struct {
	Enabled    bool                 `json:"enabled"`
	AutoStatus bool                 `json:"autoStatus"`
	LastPollAt *time.Time           `json:"lastPollAt,omitempty"`
	LastError  string               `json:"lastError,omitempty"`
	Bubbles    map[string]BubblePRs `json:"bubbles"`
}

type storeState struct {
	Version    int                  `json:"version"`
	LastPollAt time.Time            `json:"lastPollAt,omitempty"`
	LastError  string               `json:"lastError,omitempty"`
	Bubbles    map[string]BubblePRs `json:"bubbles"`
	// AutoApplied remembers, per bubble, the last automatic status change and the PRs behind it
	// (e.g. "pr_open:#78"). The same change is never applied twice, so a status the user sets by
	// hand afterwards is respected until the PRs change.
	AutoApplied map[string]string `json:"autoApplied,omitempty"`
}

// Store keeps the last poll's results in a JSON file, written atomically. It is safe for
// concurrent use.
type Store struct {
	mu   sync.RWMutex
	path string
	st   storeState
}

// OpenStore loads path. A missing, unreadable or newer-version file starts an empty store: it is a
// cache that the next poll rebuilds.
func OpenStore(path string) *Store {
	s := &Store{path: path, st: emptyState()}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("[github] no se pudo leer %s, se empieza vacío: %v", path, err)
		}
		return s
	}
	var st storeState
	if err := json.Unmarshal(data, &st); err != nil {
		log.Printf("[github] %s está corrupto, se empieza vacío: %v", path, err)
		return s
	}
	if st.Version > storeVersion {
		log.Printf("[github] %s es de una versión más nueva de Orbit (%d), se empieza vacío", path, st.Version)
		return s
	}
	s.st = normalize(st)
	return s
}

func emptyState() storeState {
	return storeState{Version: storeVersion, Bubbles: map[string]BubblePRs{}, AutoApplied: map[string]string{}}
}

func normalize(st storeState) storeState {
	st.Version = storeVersion
	if st.Bubbles == nil {
		st.Bubbles = map[string]BubblePRs{}
	}
	if st.AutoApplied == nil {
		st.AutoApplied = map[string]string{}
	}
	return st
}

// LastPollAt is when the last poll started (zero if never).
func (s *Store) LastPollAt() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.st.LastPollAt
}

// Report returns the stored PRs of the bubbles in keep (all of them when keep is nil).
func (s *Store) Report(keep map[string]bool) Report {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r := Report{LastError: s.st.LastError, Bubbles: make(map[string]BubblePRs, len(s.st.Bubbles))}
	if !s.st.LastPollAt.IsZero() {
		t := s.st.LastPollAt
		r.LastPollAt = &t
	}
	for id, b := range s.st.Bubbles {
		if keep != nil && !keep[id] {
			continue
		}
		b.PRs = append([]PR(nil), b.PRs...)
		r.Bubbles[id] = b
	}
	return r
}

// snapshot returns a deep copy the poller works on without holding the lock.
func (s *Store) snapshot() storeState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := storeState{
		Version:     s.st.Version,
		LastPollAt:  s.st.LastPollAt,
		LastError:   s.st.LastError,
		Bubbles:     make(map[string]BubblePRs, len(s.st.Bubbles)),
		AutoApplied: make(map[string]string, len(s.st.AutoApplied)),
	}
	for id, b := range s.st.Bubbles {
		b.PRs = append([]PR(nil), b.PRs...)
		cp.Bubbles[id] = b
	}
	for id, k := range s.st.AutoApplied {
		cp.AutoApplied[id] = k
	}
	return cp
}

// replace makes st the current state and writes it to disk atomically. The in-memory state is
// updated even when the write fails (the error is returned): losing LastPollAt or AutoApplied
// would make the poller run every minute and re-apply statuses the user changed by hand.
func (s *Store) replace(st storeState) error {
	st = normalize(st)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st = st
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.path, data)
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
