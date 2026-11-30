package mcp

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testBubbles(root string) []map[string]interface{} {
	// Order mimics /api/bubbles: the root checkout is listed first.
	return []map[string]interface{}{
		{"id": "demo-root", "name": "Demo", "path": filepath.Join(root, "Demo")},
		{"id": "demo-feature-prj-101", "name": "PRJ-101", "path": filepath.Join(root, "Demo-feature-PRJ-101")},
		{"id": "demo-nested", "name": "nested", "path": filepath.Join(root, "Demo", ".worktrees", "feature-x")},
		{"id": "no-path", "name": "sin ruta", "path": ""},
	}
}

func TestBubbleForDir(t *testing.T) {
	root := t.TempDir()
	bubbles := testBubbles(root)

	cases := []struct {
		name string
		dir  string
		want string
	}{
		{"exact root", filepath.Join(root, "Demo"), "demo-root"},
		{"subdir of root", filepath.Join(root, "Demo", "src", "main"), "demo-root"},
		{"sibling worktree sharing the root prefix", filepath.Join(root, "Demo-feature-PRJ-101"), "demo-feature-prj-101"},
		{"subdir of sibling worktree", filepath.Join(root, "Demo-feature-PRJ-101", "server"), "demo-feature-prj-101"},
		{"nested worktree wins over its root", filepath.Join(root, "Demo", ".worktrees", "feature-x", "src"), "demo-nested"},
		{"name that only shares a prefix", filepath.Join(root, "Demonstration"), ""},
		{"unrelated dir", filepath.Join(root, "Other"), ""},
		{"empty dir", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := bubbleForDir(bubbles, tc.dir)
			gotID := ""
			if got != nil {
				gotID, _ = got["id"].(string)
			}
			if gotID != tc.want {
				t.Fatalf("bubbleForDir(%q) = %q, want %q", tc.dir, gotID, tc.want)
			}
		})
	}
}

func TestBubbleForDirIgnoresListOrder(t *testing.T) {
	root := t.TempDir()
	bubbles := testBubbles(root)
	// Reverse the list: the most specific bubble must still win.
	for i, j := 0, len(bubbles)-1; i < j; i, j = i+1, j-1 {
		bubbles[i], bubbles[j] = bubbles[j], bubbles[i]
	}
	got := bubbleForDir(bubbles, filepath.Join(root, "Demo", ".worktrees", "feature-x"))
	if got == nil || got["id"] != "demo-nested" {
		t.Fatalf("expected demo-nested, got %v", got)
	}
}

func TestBubbleForDirCaseHandling(t *testing.T) {
	root := t.TempDir()
	bubbles := testBubbles(root)
	upper := strings.ToUpper(filepath.Join(root, "Demo-feature-PRJ-101"))
	got := bubbleForDir(bubbles, upper)
	if runtime.GOOS == "windows" {
		if got == nil || got["id"] != "demo-feature-prj-101" {
			t.Fatalf("windows paths must match case-insensitively, got %v", got)
		}
		return
	}
	if got != nil {
		t.Fatalf("non-windows paths must stay case-sensitive, got %v", got)
	}
}
