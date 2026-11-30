package bubble

import (
	"errors"
	"fmt"
	"strings"
)

// TaskStatuses are the lifecycle statuses a bubble can carry, in workflow order. The empty
// status means "Sin estado". Keep in sync with TASK_STATUS_CONFIG in web/static/js/state.js.
var TaskStatuses = []string{"in_progress", "pending", "queued", "review", "pr_open", "done"}

// ErrInvalidTaskStatus is returned (wrapped) for a status outside TaskStatuses.
var ErrInvalidTaskStatus = errors.New("estado de tarea inválido")

// NormalizeTaskStatus trims and lowercases s and maps "none" to the empty status. Any value
// that is not a known status is rejected, so a typo such as "pr-open" is not saved as an
// unknown status that the dashboard would show as "Sin estado".
func NormalizeTaskStatus(s string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(s))
	if v == "" || v == "none" {
		return "", nil
	}
	for _, known := range TaskStatuses {
		if v == known {
			return v, nil
		}
	}
	return "", fmt.Errorf("%w %q: usa %s o vacío", ErrInvalidTaskStatus, s, strings.Join(TaskStatuses, ", "))
}
