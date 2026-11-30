package githubprs

import (
	"sort"
	"strconv"
	"strings"
)

// Bubble task statuses this package reads or sets (see TASK_STATUS_CONFIG in the dashboard).
const (
	StatusPROpen = "pr_open"
	StatusDone   = "done"
)

// PR states as GitHub reports them.
const (
	StateOpen   = "OPEN"
	StateMerged = "MERGED"
	StateClosed = "CLOSED"
)

// Statuses a bubble may leave automatically. Moves are forward-only: "done" is never left, and
// only a pr_open bubble moves to done. A bubble still being worked on (in_progress, pending,
// queued, review or no status) is never closed by a merged PR: it may be an old PR of a reused
// branch, or work added to the branch after its PR was merged.
var (
	toPROpenFrom = map[string]bool{"": true, "in_progress": true, "pending": true, "queued": true, "review": true}
	toDoneFrom   = map[string]bool{StatusPROpen: true}
)

// nextStatus decides the automatic status of a bubble from its PRs. It returns the target status
// and a key naming the change and the PRs behind it ("pr_open:#78"), or two empty strings when the
// bubble stays as it is:
//   - at least one OPEN PR moves "", in_progress, pending, queued and review to pr_open;
//   - no OPEN PR and at least one MERGED moves pr_open (and only pr_open) to done, so a hotfix with
//     a PR to production and another to development is done only once both are merged. PRs closed
//     without merging are ignored then: they are usually attempts replaced by the merged one;
//   - a done bubble, a bubble not in pr_open whose PRs are all merged, or one whose PRs were all
//     closed without merging, never changes.
func nextStatus(current string, prs []PR) (target, key string) {
	cur := strings.ToLower(strings.TrimSpace(current))
	if cur == "none" {
		cur = ""
	}
	if cur == StatusDone || len(prs) == 0 {
		return "", ""
	}
	var open, merged []int
	for _, pr := range prs {
		switch pr.State {
		case StateOpen:
			open = append(open, pr.Number)
		case StateMerged:
			merged = append(merged, pr.Number)
		}
	}
	switch {
	case len(open) > 0:
		if toPROpenFrom[cur] {
			return StatusPROpen, changeKey(StatusPROpen, open)
		}
	case len(merged) > 0:
		if toDoneFrom[cur] {
			return StatusDone, changeKey(StatusDone, merged)
		}
	}
	return "", ""
}

func changeKey(target string, numbers []int) string {
	sorted := append([]int(nil), numbers...)
	sort.Ints(sorted)
	parts := make([]string, len(sorted))
	for i, n := range sorted {
		parts[i] = "#" + strconv.Itoa(n)
	}
	return target + ":" + strings.Join(parts, ",")
}
