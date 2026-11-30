package bubble

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPlannedBranch(t *testing.T) {
	cases := []struct {
		ws         WorkspaceType
		id, prefix string
		want       string
	}{
		// Aditum: start-worktree.sh turns a bare TAR-<n> into feature/TAR-<n>; other IDs stay as is.
		{WorkspaceAditum, "TAR-12", "", "feature/TAR-12"},
		{WorkspaceAditum, "PRJ-101", "", "PRJ-101"},
		{WorkspaceAditum, "PRJ-101", "hotfix", "hotfix/PRJ-101"},
		{WorkspaceAditum, "TAR-12", "hotfix", "hotfix/TAR-12"},
		{WorkspaceAditum, "PRJ-101", "feature", "feature/PRJ-101"},
		// Brif: feat/ by default, fix/ for hotfixes.
		{WorkspaceBrif, "PRJ-101", "", "feat/PRJ-101"},
		{WorkspaceBrif, "PRJ-101", "hotfix", "fix/PRJ-101"},
		{WorkspaceBrif, "PRJ-101", "feature", "feat/PRJ-101"},
		// Generic workspaces: no prefix unless asked.
		{"demo", "PRJ-101", "", "PRJ-101"},
		{"demo", "PRJ-101", "hotfix", "hotfix/PRJ-101"},
		{"demo", "PRJ-101", "feature", "feature/PRJ-101"},
		// A task ID that already names a branch is left alone.
		{"demo", "release/PRJ-101", "hotfix", "release/PRJ-101"},
	}
	for _, c := range cases {
		if got := PlannedBranch(c.ws, c.id, c.prefix); got != c.want {
			t.Errorf("PlannedBranch(%s, %s, %q) = %s, want %s", c.ws, c.id, c.prefix, got, c.want)
		}
	}

	if got := PlannedBase(WorkspaceInfo{Type: "demo", DefaultBase: "develop"}, ""); got != "develop" {
		t.Errorf("generic base = %s", got)
	}
	if got := PlannedBase(WorkspaceInfo{Type: "demo"}, "origin/main"); got != "main" {
		t.Errorf("explicit base = %s", got)
	}
	if got := PlannedBase(WorkspaceInfo{Type: WorkspaceAditum, DefaultBase: "x"}, ""); got != "development" {
		t.Errorf("aditum base = %s", got)
	}
}

func TestCreateBubbleWithBranchPrefix(t *testing.T) {
	tmpDir := t.TempDir()
	repoDir := filepath.Join(tmpDir, "repo")
	if err := os.MkdirAll(repoDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", repoDir, "init", "-b", "main").Run(); err != nil {
		t.Skipf("git not available: %v", err)
	}
	_ = exec.Command("git", "-C", repoDir, "config", "user.email", "test@orbit.local").Run()
	_ = exec.Command("git", "-C", repoDir, "config", "user.name", "Orbit Tester").Run()
	_ = exec.Command("git", "-C", repoDir, "commit", "--allow-empty", "-m", "init").Run()

	// A seeded workspaces.json keeps NewManager from registering the default workspaces.
	dataDir := filepath.Join(tmpDir, "data")
	_ = os.MkdirAll(dataDir, 0755)
	seed, _ := json.Marshal([]WorkspaceInfo{{ID: "demo", Name: "Demo", Type: "demo", BasePath: repoDir, DefaultBase: "main"}})
	if err := os.WriteFile(filepath.Join(dataDir, "workspaces.json"), seed, 0644); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(dataDir)

	if _, err := mgr.CreateBubble(CreateBubbleRequest{Workspace: "demo", TaskID: "PRJ-101", BranchPrefix: "bugfix", IsWorktree: true}); err == nil {
		t.Fatal("an unknown prefix must be rejected")
	}
	b, err := mgr.CreateBubble(CreateBubbleRequest{Workspace: "demo", TaskID: "PRJ-101", BranchPrefix: "Hotfix", BaseBranch: "main", IsWorktree: true})
	if err != nil {
		t.Fatalf("CreateBubble: %v", err)
	}
	if b.Branch != "hotfix/PRJ-101" || filepath.Base(b.Path) != "hotfix-PRJ-101" {
		t.Fatalf("bubble = branch %q path %q", b.Branch, b.Path)
	}
	_ = mgr.DeleteBubble(b.ID)
}
