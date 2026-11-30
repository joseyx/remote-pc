package bubble

import (
	"fmt"
	"regexp"
	"strings"
)

// Branch prefixes accepted by CreateBubbleRequest.BranchPrefix.
const (
	BranchPrefixFeature = "feature"
	BranchPrefixHotfix  = "hotfix"
)

// aditumAutoFeature is the rule of start-worktree.sh: a bare TAR-<n> becomes feature/TAR-<n>; any
// other target is used as the branch name as is.
var aditumAutoFeature = regexp.MustCompile(`^TAR-[0-9]+$`)

func checkBranchPrefix(prefix string) error {
	switch prefix {
	case "", BranchPrefixFeature, BranchPrefixHotfix:
		return nil
	}
	return fmt.Errorf("branchPrefix inválido %q: usa \"feature\", \"hotfix\" o vacío", prefix)
}

// prefixedTaskID applies a branch prefix to a task ID with each workspace type's naming:
// Brif uses feat/ and fix/, every other type feature/ and hotfix/. Without a prefix, or when the
// task ID already names a branch ("x/y"), it returns the task ID unchanged, so each workspace keeps
// its previous default.
func prefixedTaskID(wsType WorkspaceType, taskID, prefix string) string {
	if prefix == "" || taskID == "" || strings.Contains(taskID, "/") {
		return taskID
	}
	if wsType == WorkspaceBrif {
		if prefix == BranchPrefixHotfix {
			return "fix/" + taskID
		}
		return "feat/" + taskID
	}
	return prefix + "/" + taskID
}

// PlannedBranch is the branch CreateBubble creates for taskID with that prefix (when no existing
// branch is cloned).
func PlannedBranch(wsType WorkspaceType, taskID, prefix string) string {
	target := prefixedTaskID(wsType, taskID, prefix)
	switch wsType {
	case WorkspaceAditum:
		if aditumAutoFeature.MatchString(target) {
			return "feature/" + target
		}
	case WorkspaceBrif:
		if !strings.HasPrefix(target, "feat/") && !strings.HasPrefix(target, "fix/") {
			return "feat/" + target
		}
	}
	return target
}

// PlannedBase is the base branch CreateBubble uses when base is empty.
func PlannedBase(ws WorkspaceInfo, base string) string {
	if b := strings.TrimPrefix(strings.TrimSpace(base), "origin/"); b != "" {
		return b
	}
	switch ws.Type {
	case WorkspaceAditum:
		return "development" // start-worktree.sh default
	case WorkspaceBrif:
		return "develop"
	}
	if ws.DefaultBase != "" {
		return ws.DefaultBase
	}
	return "main"
}
