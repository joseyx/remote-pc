package project

import (
	"sort"
	"strings"
	"time"
)

// BubbleInfo is what the view needs from a bubble (kept apart from the bubble package so this one
// stays free of git and process management).
type BubbleInfo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Branch     string `json:"branch"`
	Path       string `json:"path"`
	DevRunning bool   `json:"devRunning"`
	IsWorktree bool   `json:"-"`
}

// Counts summarizes the tasks of a phase or project. External tasks are never counted.
type Counts struct {
	Total      int `json:"total"`
	Pending    int `json:"pending"`
	InProgress int `json:"inProgress"`
	Review     int `json:"review"`
	Done       int `json:"done"`
	Blocked    int `json:"blocked"`
	Ready      int `json:"ready"`
	Waiting    int `json:"waiting"`
}

func (c *Counts) add(tv TaskView) {
	c.Total++
	switch tv.Status {
	case StatusPending:
		c.Pending++
	case StatusInProgress:
		c.InProgress++
	case StatusReview:
		c.Review++
	case StatusDone:
		c.Done++
	case StatusBlocked:
		c.Blocked++
	}
	if tv.Ready {
		c.Ready++
	}
	if tv.Waiting {
		c.Waiting++
	}
}

// TaskView is a task plus what Orbit computes for it.
type TaskView struct {
	Task
	Bubble      *BubbleInfo `json:"bubble,omitempty"`
	Ready       bool        `json:"ready"`
	Waiting     bool        `json:"waiting"`             // has an active wait
	BlockedBy   []string    `json:"blockedBy,omitempty"` // keys of dependencies not done yet
	UnknownDeps []string    `json:"unknownDeps,omitempty"`
	// PlannedBranch and PlannedBase say what "create bubble" would create (tasks without a bubble).
	PlannedBranch string `json:"plannedBranch,omitempty"`
	PlannedBase   string `json:"plannedBase,omitempty"`
}

// PhaseView is a phase plus the counts of its tasks.
type PhaseView struct {
	Phase
	Progress Counts `json:"progress"`
}

// View is a project with everything computed: per-task readiness and bubble, per-phase progress,
// totals and the tasks ready to start.
type View struct {
	ID          string      `json:"id"`
	Workspace   string      `json:"workspace"`
	Name        string      `json:"name"`
	ShortName   string      `json:"shortName"` // effective: the name when unset
	Color       string      `json:"color"`     // effective: derived from the ID when unset
	Description string      `json:"description,omitempty"`
	URL         string      `json:"url,omitempty"`
	CreatedAt   time.Time   `json:"createdAt"`
	UpdatedAt   time.Time   `json:"updatedAt"`
	LastSyncAt  *time.Time  `json:"lastSyncAt,omitempty"`
	Phases      []PhaseView `json:"phases"`
	Tasks       []TaskView  `json:"tasks"`
	Totals      Counts      `json:"totals"`
	ReadyTasks  []string    `json:"readyTasks"` // keys, in project order
	// WorkspaceFound is false when the project's workspace is not registered in Orbit (no bubbles
	// can be matched or created).
	WorkspaceFound bool `json:"workspaceFound"`
}

// Summary is a project in the list: no tasks, just counts.
type Summary struct {
	ID         string     `json:"id"`
	Workspace  string     `json:"workspace"`
	Name       string     `json:"name"`
	ShortName  string     `json:"shortName"`
	Color      string     `json:"color"`
	URL        string     `json:"url,omitempty"`
	UpdatedAt  time.Time  `json:"updatedAt"`
	LastSyncAt *time.Time `json:"lastSyncAt,omitempty"`
	Phases     int        `json:"phases"`
	Totals     Counts     `json:"totals"`
}

// ViewOptions are the inputs of a view that do not live in the project.
type ViewOptions struct {
	// Today is the local date (YYYY-MM-DD) waits are compared with.
	Today string
	// Bubbles are the bubbles of the project's workspace; nil when the workspace is unknown.
	Bubbles        []BubbleInfo
	WorkspaceFound bool
	// Plan returns the branch and base a new bubble would get for a task in a phase (optional).
	Plan func(taskID string, phase Phase) (branch, base string)
}

// Today returns now as the date waits are compared with.
func Today(now time.Time) string {
	return now.Local().Format(dateLayout)
}

// WaitActive reports whether w still holds a task on today's date.
func WaitActive(w *Wait, today string) bool {
	if w == nil {
		return false
	}
	return w.Until == "" || w.Until >= today // same layout: string order is date order
}

// BranchToken is the identifier a task's bubble carries in its branch or name: the external ID,
// or the key when there is none.
func (t Task) BranchToken() string {
	if t.ExternalID != "" {
		return t.ExternalID
	}
	return t.Key
}

// Compute builds the view of p.
func Compute(p Project, opts ViewOptions) View {
	v := View{
		ID: p.ID, Workspace: p.Workspace, Name: p.Name, Description: p.Description, URL: p.URL,
		ShortName: p.DisplayShortName(), Color: p.DisplayColor(),
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, LastSyncAt: p.LastSyncAt,
		WorkspaceFound: opts.WorkspaceFound,
		ReadyTasks:     []string{},
	}
	if opts.Today == "" {
		opts.Today = Today(time.Now())
	}

	byRef := map[string]int{}
	for i, t := range p.Tasks {
		byRef[strings.ToLower(t.Key)] = i
	}
	for i, t := range p.Tasks {
		if t.ExternalID != "" {
			if _, taken := byRef[strings.ToLower(t.ExternalID)]; !taken {
				byRef[strings.ToLower(t.ExternalID)] = i
			}
		}
	}

	phaseCounts := map[string]*Counts{}
	for _, ph := range p.Phases {
		phaseCounts[strings.ToLower(ph.ID)] = &Counts{}
	}

	v.Tasks = make([]TaskView, 0, len(p.Tasks))
	for _, t := range p.Tasks {
		tv := TaskView{Task: t.clone(), Waiting: WaitActive(t.Wait, opts.Today)}
		for _, dep := range t.DependsOn {
			j, ok := byRef[strings.ToLower(dep)]
			if !ok {
				tv.UnknownDeps = append(tv.UnknownDeps, dep)
				continue
			}
			if p.Tasks[j].Status != StatusDone {
				tv.BlockedBy = append(tv.BlockedBy, p.Tasks[j].Key)
			}
		}
		tv.Ready = !t.External && t.Status == StatusPending && len(tv.BlockedBy) == 0 && !tv.Waiting
		if !t.External {
			tv.Bubble = MatchBubble(t.BranchToken(), opts.Bubbles)
			if tv.Bubble == nil && opts.Plan != nil && opts.WorkspaceFound {
				ph, _ := p.FindPhase(t.PhaseID)
				tv.PlannedBranch, tv.PlannedBase = opts.Plan(t.BranchToken(), ph)
			}
			if c := phaseCounts[strings.ToLower(t.PhaseID)]; c != nil {
				c.add(tv)
			}
			v.Totals.add(tv)
			if tv.Ready {
				v.ReadyTasks = append(v.ReadyTasks, t.Key)
			}
		}
		v.Tasks = append(v.Tasks, tv)
	}

	phases := append([]Phase(nil), p.Phases...)
	sort.SliceStable(phases, func(i, j int) bool { return phases[i].Order < phases[j].Order })
	v.Phases = make([]PhaseView, 0, len(phases))
	for _, ph := range phases {
		ph.ExitCriteria = append([]string(nil), ph.ExitCriteria...)
		v.Phases = append(v.Phases, PhaseView{Phase: ph, Progress: *phaseCounts[strings.ToLower(ph.ID)]})
	}
	return v
}

// Summarize builds the list entry of p (no bubbles needed).
func Summarize(p Project, today string) Summary {
	v := Compute(p, ViewOptions{Today: today})
	return Summary{
		ID: p.ID, Workspace: p.Workspace, Name: p.Name, URL: p.URL, UpdatedAt: p.UpdatedAt,
		ShortName: p.DisplayShortName(), Color: p.DisplayColor(),
		LastSyncAt: p.LastSyncAt, Phases: len(p.Phases), Totals: v.Totals,
	}
}

// MatchBubble returns the bubble whose branch or name contains token as a whole word
// (case-insensitive; letters and digits around it break the match, so "PRJ-101" matches
// "hotfix/PRJ-101" and "hotfix/PRJ-101-PRJ-205" but not "PRJ-1010"). A branch match wins over a
// name match, and a worktree over the repository root.
func MatchBubble(token string, bubbles []BubbleInfo) *BubbleInfo {
	if token == "" {
		return nil
	}
	best, bestScore := -1, 0
	for i, b := range bubbles {
		score := 0
		if ContainsToken(b.Branch, token) {
			score = 4
		} else if ContainsToken(b.Name, token) {
			score = 2
		}
		if score == 0 {
			continue
		}
		if b.IsWorktree {
			score++
		}
		if score > bestScore || (score == bestScore && b.ID < bubbles[best].ID) {
			best, bestScore = i, score
		}
	}
	if best < 0 {
		return nil
	}
	b := bubbles[best]
	return &b
}

// ContainsToken reports whether token appears in s as a whole word, ignoring case.
func ContainsToken(s, token string) bool {
	if token == "" || len(token) > len(s) {
		return false
	}
	ls, lt := strings.ToLower(s), strings.ToLower(token)
	for from := 0; from <= len(ls)-len(lt); {
		i := strings.Index(ls[from:], lt)
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(lt)
		if (start == 0 || !isWordByte(ls[start-1])) && (end == len(ls) || !isWordByte(ls[end])) {
			return true
		}
		from = start + 1
	}
	return false
}

func isWordByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c >= 0x80
}
