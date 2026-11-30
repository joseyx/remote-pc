// Package project groups the work of a workspace into projects: phases, tasks, dependencies and
// waits, linked to the bubbles (git worktrees) where each task is done.
//
// The team's tracker stays the source of truth for task statuses. Orbit never talks to it: an AI
// agent reads the tracker with its own connector and pushes normalized statuses through MCP
// (sync_project_tasks). Orbit adds what the tracker lacks: dependencies, waits, readiness and the
// link to bubbles.
package project

import (
	"encoding/json"
	"time"
)

// Status is the normalized status of a task. The raw label of the tracker goes to ExternalStatus.
type Status string

const (
	StatusPending    Status = "pending"
	StatusInProgress Status = "in_progress"
	StatusReview     Status = "review"
	StatusDone       Status = "done"
	StatusBlocked    Status = "blocked"
)

// Statuses lists the accepted statuses, in workflow order.
var Statuses = []Status{StatusPending, StatusInProgress, StatusReview, StatusDone, StatusBlocked}

// Valid reports whether s is one of Statuses.
func (s Status) Valid() bool {
	for _, v := range Statuses {
		if s == v {
			return true
		}
	}
	return false
}

// Branch prefixes a phase can ask for when a task's bubble is created.
const (
	BranchPrefixFeature = "feature"
	BranchPrefixHotfix  = "hotfix"
)

// Project is a unit of work inside a workspace (bubble.WorkspaceInfo.ID).
type Project struct {
	ID          string     `json:"id"`
	Workspace   string     `json:"workspace"`
	Name        string     `json:"name"`
	ShortName   string     `json:"shortName,omitempty"` // sidebar label; "" = Name (see DisplayShortName)
	Color       string     `json:"color,omitempty"`     // #rrggbb; "" = derived from the ID (see DisplayColor)
	Description string     `json:"description,omitempty"`
	URL         string     `json:"url,omitempty"`
	Phases      []Phase    `json:"phases"`
	Tasks       []Task     `json:"tasks"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	LastSyncAt  *time.Time `json:"lastSyncAt,omitempty"`
}

// Phase is a stage of the project. Its branch settings are used when a task's bubble is created.
type Phase struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Order        int      `json:"order"`
	BranchPrefix string   `json:"branchPrefix,omitempty"` // "hotfix" | "feature" | "" (workspace default)
	BaseBranch   string   `json:"baseBranch,omitempty"`   // "" = workspace default
	ExitCriteria []string `json:"exitCriteria,omitempty"`
}

// Wait marks a task as on hold: it is not ready while the wait is active (no Until, or Until is
// today or later).
type Wait struct {
	Reason string `json:"reason"`
	Until  string `json:"until,omitempty"` // YYYY-MM-DD
}

// Task is an item of the project, usually a ticket of the external tracker.
type Task struct {
	Key            string    `json:"key"`                  // unique in the project, e.g. "F0-01"
	ExternalID     string    `json:"externalId,omitempty"` // ticket ID used in branch names, e.g. "PRJ-101"
	Title          string    `json:"title"`
	Summary        string    `json:"summary,omitempty"`
	PhaseID        string    `json:"phaseId,omitempty"`
	External       bool      `json:"external,omitempty"`  // dependency outside the project: no phase, not counted
	DependsOn      []string  `json:"dependsOn,omitempty"` // keys or externalIds
	Status         Status    `json:"status"`
	ExternalStatus string    `json:"externalStatus,omitempty"` // raw tracker label, display only
	Priority       string    `json:"priority,omitempty"`
	Complexity     int       `json:"complexity,omitempty"`
	URL            string    `json:"url,omitempty"`
	Wait           *Wait     `json:"wait,omitempty"`
	Notes          string    `json:"notes,omitempty"` // local only: never comes from the tracker
	UpdatedAt      time.Time `json:"updatedAt"`
}

// Definition is a project as sent to create or replace it (an import). Server-owned fields
// (createdAt, updatedAt, lastSyncAt, tasks' updatedAt) are ignored.
type Definition struct {
	ID          string      `json:"id"`
	Workspace   string      `json:"workspace"`
	Name        string      `json:"name"`
	ShortName   string      `json:"shortName"`
	Color       string      `json:"color"`
	Description string      `json:"description"`
	URL         string      `json:"url"`
	Phases      []Phase     `json:"phases"`
	Tasks       []TaskInput `json:"tasks"`
	// HasColor / HasShortName record whether the payload carried those keys: a re-import without
	// them keeps the project's current values.
	HasColor     bool `json:"-"`
	HasShortName bool `json:"-"`
}

func (d *Definition) UnmarshalJSON(b []byte) error {
	type plain Definition
	var v plain
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(b, &keys); err != nil {
		return err
	}
	*d = Definition(v)
	_, d.HasColor = keys["color"]
	_, d.HasShortName = keys["shortName"]
	return nil
}

// TaskInput is a task of a Definition. It records which local-only fields the payload carried, so
// re-importing a definition keeps the wait and notes of tasks that already existed unless the
// payload sets them explicitly (null or "" clears them).
type TaskInput struct {
	Task
	HasWait   bool `json:"-"`
	HasNotes  bool `json:"-"`
	HasStatus bool `json:"-"`
}

func (ti *TaskInput) UnmarshalJSON(b []byte) error {
	var t Task
	if err := json.Unmarshal(b, &t); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(b, &keys); err != nil {
		return err
	}
	_, ti.HasWait = keys["wait"]
	_, ti.HasNotes = keys["notes"]
	ti.HasStatus = t.Status != ""
	ti.Task = t
	return nil
}

// TaskPatch is a partial update of a task: nil fields are left as they are. "wait": null clears
// the wait (ClearWait).
type TaskPatch struct {
	Status         *Status   `json:"status"`
	ExternalStatus *string   `json:"externalStatus"`
	Title          *string   `json:"title"`
	Summary        *string   `json:"summary"`
	URL            *string   `json:"url"`
	Priority       *string   `json:"priority"`
	Notes          *string   `json:"notes"`
	DependsOn      *[]string `json:"dependsOn"`
	Wait           *Wait     `json:"wait"`
	ClearWait      bool      `json:"-"`
}

func (p *TaskPatch) UnmarshalJSON(b []byte) error {
	type plain TaskPatch
	var v plain
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(b, &keys); err != nil {
		return err
	}
	*p = TaskPatch(v)
	if raw, ok := keys["wait"]; ok && string(raw) == "null" {
		p.ClearWait = true
	}
	return nil
}

// SyncItem is one task reported by the bridge agent. Key or ExternalID identifies the task (either
// value is looked up in both). An empty Status keeps the current one.
type SyncItem struct {
	Key            string  `json:"key"`
	ExternalID     string  `json:"externalId"`
	Status         Status  `json:"status"`
	ExternalStatus *string `json:"externalStatus"`
	Title          *string `json:"title"`
	URL            *string `json:"url"`
}

// Sync results per item.
const (
	SyncUpdated  = "updated"
	SyncNotFound = "not_found"
	SyncInvalid  = "invalid"
)

// SyncResult tells what happened to one SyncItem.
type SyncResult struct {
	Ref    string `json:"ref"`           // the key or externalId sent
	Key    string `json:"key,omitempty"` // the task it resolved to
	Result string `json:"result"`
	Error  string `json:"error,omitempty"`
}
