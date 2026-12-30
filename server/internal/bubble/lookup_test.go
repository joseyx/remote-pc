package bubble

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBubbleForDir_MostSpecificFolderWins(t *testing.T) {
	root := t.TempDir()
	app := &Bubble{ID: "app", Path: filepath.Join(root, "app")}
	nested := &Bubble{ID: "nested", Path: filepath.Join(root, "app", "worktrees", "fix-login")}
	sibling := &Bubble{ID: "sibling", Path: filepath.Join(root, "app-feature-x")}
	noPath := &Bubble{ID: "nopath"}
	bubbles := []*Bubble{nested, sibling, app, noPath, nil}

	cases := map[string]string{
		filepath.Join(root, "app"):                                  "app",
		filepath.Join(root, "app", "src"):                           "app",
		filepath.Join(root, "app", "worktrees", "fix-login", "pkg"): "nested",
		filepath.Join(root, "app-feature-x"):                        "sibling",
		filepath.Join(root, "other"):                                "",
		"":                                                          "",
	}
	for dir, want := range cases {
		got := ""
		if b := bubbleForDir(bubbles, dir); b != nil {
			got = b.ID
		}
		if got != want {
			t.Errorf("bubbleForDir(%q) = %q, want %q", dir, got, want)
		}
	}
}

func TestBubbleForDir_WindowsIgnoresCase(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("paths are case-sensitive outside Windows")
	}
	b := &Bubble{ID: "brif", Path: `C:\Work\Brif`}
	if got := bubbleForDir([]*Bubble{b}, strings.ToLower(`C:\Work\Brif\src`)); got == nil || got.ID != "brif" {
		t.Fatalf("expected a case-insensitive match, got %v", got)
	}
}
