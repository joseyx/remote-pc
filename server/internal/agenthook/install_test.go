package agenthook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testCommand = `"C:\Program Files\Orbit\orbit.exe" hook agy`

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("%s is not valid JSON: %v\n%s", path, err, data)
	}
	return m
}

func TestInstallAgy_CreatesFileWithDocumentedShape(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "hooks.json")
	changed, err := InstallAgy(path, testCommand)
	if err != nil || !changed {
		t.Fatalf("InstallAgy: changed=%v err=%v", changed, err)
	}
	entry, ok := readJSON(t, path)[HookName].(map[string]any)
	if !ok || entry["enabled"] != true {
		t.Fatalf("missing or disabled orbit entry: %v", entry)
	}
	// Non-tool events: an array of handler objects.
	for _, ev := range []string{"SessionStart", "PreInvocation", "Stop"} {
		handlers, ok := entry[ev].([]any)
		if !ok || len(handlers) != 1 {
			t.Fatalf("%s must be an array of one handler, got %v", ev, entry[ev])
		}
		h := handlers[0].(map[string]any)
		if h["type"] != "command" || h["command"] != testCommand || h["timeout"] != float64(hookTimeoutSeconds) {
			t.Fatalf("%s handler = %v", ev, h)
		}
	}
	// Tool events: an array of matcher groups holding handlers.
	for _, ev := range []string{"PreToolUse", "PostToolUse"} {
		groups, ok := entry[ev].([]any)
		if !ok || len(groups) != 1 {
			t.Fatalf("%s must be an array of one matcher group, got %v", ev, entry[ev])
		}
		g := groups[0].(map[string]any)
		hooks, _ := g["hooks"].([]any)
		if g["matcher"] != ".*" || len(hooks) != 1 || hooks[0].(map[string]any)["command"] != testCommand {
			t.Fatalf("%s group = %v", ev, g)
		}
	}
	if _, err := os.Stat(path + ".orbit-backup"); !os.IsNotExist(err) {
		t.Fatal("no backup is needed when the file did not exist")
	}
}

func TestInstallAgy_KeepsOtherHooksAndTheirOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	original := `{
  "zeta-linter": {"PostToolUse": [{"matcher": "run_command", "hooks": [{"type": "command", "command": "node lint.js"}]}]},
  "alpha-reminder": {"enabled": false, "PreInvocation": [{"type": "command", "command": "node remind.js"}]}
}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallAgy(path, testCommand); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	text := string(data)
	z, a, o := strings.Index(text, `"zeta-linter"`), strings.Index(text, `"alpha-reminder"`), strings.Index(text, `"orbit"`)
	if z < 0 || a < 0 || o < 0 || !(z < a && a < o) {
		t.Fatalf("existing entries must keep their order with orbit appended:\n%s", text)
	}
	m := readJSON(t, path)
	if m["alpha-reminder"].(map[string]any)["enabled"] != false {
		t.Fatalf("other entries must be kept as they were: %v", m["alpha-reminder"])
	}
	backup, err := os.ReadFile(path + ".orbit-backup")
	if err != nil || string(backup) != original {
		t.Fatalf("the original file must be backed up once: err=%v\n%s", err, backup)
	}
}

func TestInstallAgy_IsIdempotentAndUpdatesTheCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	if _, err := InstallAgy(path, testCommand); err != nil {
		t.Fatal(err)
	}
	if changed, err := InstallAgy(path, testCommand); err != nil || changed {
		t.Fatalf("second install must change nothing: changed=%v err=%v", changed, err)
	}
	if changed, err := InstallAgy(path, `orbit hook agy`); err != nil || !changed {
		t.Fatalf("a new command must replace the old one: changed=%v err=%v", changed, err)
	}
	stop := readJSON(t, path)[HookName].(map[string]any)["Stop"].([]any)[0].(map[string]any)
	if stop["command"] != "orbit hook agy" {
		t.Fatalf("command not updated: %v", stop)
	}
}

func TestInstallAgy_LeavesInvalidJSONAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	broken := `{"mine": {` // a half-written file
	if err := os.WriteFile(path, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallAgy(path, testCommand); err == nil {
		t.Fatal("expected an error for invalid JSON")
	}
	if data, _ := os.ReadFile(path); string(data) != broken {
		t.Fatalf("an invalid file must not be touched, got %s", data)
	}
}

func TestUninstallAgy_RemovesOnlyOrbit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hooks.json")
	if changed, err := UninstallAgy(path); err != nil || changed {
		t.Fatalf("uninstall without a file: changed=%v err=%v", changed, err)
	}
	if err := os.WriteFile(path, []byte(`{"mine": {"Stop": [{"type": "command", "command": "x"}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallAgy(path, testCommand); err != nil {
		t.Fatal(err)
	}
	if changed, err := UninstallAgy(path); err != nil || !changed {
		t.Fatalf("UninstallAgy: changed=%v err=%v", changed, err)
	}
	m := readJSON(t, path)
	if _, ok := m[HookName]; ok {
		t.Fatal("orbit entry still present")
	}
	if _, ok := m["mine"]; !ok {
		t.Fatal("other entries must stay")
	}
}

func TestAgyHookCommand_QuotesPathsWithSpaces(t *testing.T) {
	got := AgyHookCommand(`C:\Users\Me\Personal Projects\orbit-dev.exe`, "--data-dir", `C:\Temp\orbit dev`)
	want := `"C:\Users\Me\Personal Projects\orbit-dev.exe" hook agy --data-dir "C:\Temp\orbit dev"`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if got := AgyHookCommand(`/usr/local/bin/orbit`); got != `/usr/local/bin/orbit hook agy` {
		t.Fatalf("plain path must stay unquoted, got %s", got)
	}
}
