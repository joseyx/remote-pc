package bubble

import (
	"errors"
	"testing"
)

func TestNormalizeTaskStatus(t *testing.T) {
	valid := map[string]string{
		"":            "",
		"none":        "",
		"  NONE ":     "",
		"pr_open":     "pr_open",
		" PR_OPEN ":   "pr_open",
		"in_progress": "in_progress",
		"pending":     "pending",
		"queued":      "queued",
		"review":      "review",
		"Done":        "done",
	}
	for in, want := range valid {
		got, err := NormalizeTaskStatus(in)
		if err != nil || got != want {
			t.Errorf("NormalizeTaskStatus(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"pr-open", "PR abierta", "blocked", "finalizada"} {
		if _, err := NormalizeTaskStatus(in); !errors.Is(err, ErrInvalidTaskStatus) {
			t.Errorf("NormalizeTaskStatus(%q) should fail with ErrInvalidTaskStatus, got %v", in, err)
		}
	}
}

// An unknown status is rejected before the manager touches its state or the disk.
func TestUnknownTaskStatusIsRejected(t *testing.T) {
	m := &Manager{}
	bad := "pr-open"
	if err := m.UpdateBubbleMetadata("demo-root", nil, nil, &bad); !errors.Is(err, ErrInvalidTaskStatus) {
		t.Fatalf("UpdateBubbleMetadata accepted %q: %v", bad, err)
	}
	if _, err := m.CreateBubble(CreateBubbleRequest{Workspace: "demo", TaskID: "PRJ-1", TaskStatus: bad}); !errors.Is(err, ErrInvalidTaskStatus) {
		t.Fatalf("CreateBubble accepted %q: %v", bad, err)
	}
}
