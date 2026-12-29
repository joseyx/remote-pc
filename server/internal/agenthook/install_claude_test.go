package agenthook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testClaudeExe = `C:\Program Files\Orbit\orbit.exe`

// userClaudeSettings is shaped like a real user file: other settings around the hooks, and two
// PostToolUse hooks of the user's own.
const userClaudeSettings = `{
  "theme": "dark",
  "permissions": {"allow": ["Bash(git status)"]},
  "hooks": {
    "PostToolUse": [
      {"matcher": "Edit|Write", "hooks": [{"type": "command", "command": "python C:/hooks/lint.py"}]},
      {"matcher": "Edit|Write", "hooks": [{"type": "command", "command": "python C:/hooks/format.py"}]}
    ]
  },
  "statusLine": {"type": "command", "command": "statusline.cmd"}
}
`

func writeSettings(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

type testGroup struct {
	Matcher string `json:"matcher"`
	Hooks   []struct {
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
		Timeout int      `json:"timeout"`
	} `json:"hooks"`
}

func readClaudeHooks(t *testing.T, path string) map[string][]testGroup {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Hooks map[string][]testGroup `json:"hooks"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("%s is not valid JSON: %v\n%s", path, err, data)
	}
	return s.Hooks
}

func orbitGroups(groups []testGroup) []testGroup {
	var out []testGroup
	for _, g := range groups {
		for _, h := range g.Hooks {
			if len(h.Args) >= 2 && h.Args[0] == "hook" && h.Args[1] == AgentClaude {
				out = append(out, g)
			}
		}
	}
	return out
}

func TestClaudeSettingsPath(t *testing.T) {
	if got := ClaudeSettingsPath(`C:\Users\me`, ""); got != filepath.Join(`C:\Users\me`, ".claude", "settings.json") {
		t.Fatalf("default path = %s", got)
	}
	if got := ClaudeSettingsPath(`C:\Users\me`, `D:\claude`); got != filepath.Join(`D:\claude`, "settings.json") {
		t.Fatalf("CLAUDE_CONFIG_DIR path = %s", got)
	}
}

func TestInstallClaude_CreatesTheDocumentedShape(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude", "settings.json")
	changed, err := InstallClaude(path, testClaudeExe, "--data-dir", `C:\data dir`)
	if err != nil || !changed {
		t.Fatalf("InstallClaude: changed=%v err=%v", changed, err)
	}
	hooks := readClaudeHooks(t, path)
	for _, e := range claudeEvents {
		groups := hooks[e.event]
		if len(groups) != 1 || groups[0].Matcher != e.matcher || len(groups[0].Hooks) != 1 {
			t.Fatalf("%s: want one group with matcher %q, got %+v", e.event, e.matcher, groups)
		}
		h := groups[0].Hooks[0]
		// Exec form: the path and its spaces reach the process untouched, with no shell between.
		if h.Type != "command" || h.Command != testClaudeExe || strings.Join(h.Args, "|") != `hook|claude|--data-dir|C:\data dir` || h.Timeout != hookTimeoutSeconds {
			t.Fatalf("%s: unexpected handler %+v", e.event, h)
		}
	}
}

func TestInstallClaude_KeepsTheUsersSettingsAndHooks(t *testing.T) {
	path := writeSettings(t, userClaudeSettings)
	if _, err := InstallClaude(path, testClaudeExe); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	var top orderedObject
	if obj, err := parseOrderedObject(data); err != nil {
		t.Fatal(err)
	} else {
		top = *obj
	}
	if strings.Join(top.keys, ",") != "theme,permissions,hooks,statusLine" {
		t.Fatalf("settings keys or their order changed: %v", top.keys)
	}
	if !jsonEqual(top.values["permissions"], json.RawMessage(`{"allow": ["Bash(git status)"]}`)) {
		t.Fatalf("permissions changed: %s", top.values["permissions"])
	}
	post := readClaudeHooks(t, path)["PostToolUse"]
	if len(post) != 3 || post[0].Hooks[0].Command != "python C:/hooks/lint.py" || post[1].Hooks[0].Command != "python C:/hooks/format.py" {
		t.Fatalf("the user's PostToolUse hooks must stay first and unchanged, got %+v", post)
	}
	if len(orbitGroups(post)) != 1 {
		t.Fatalf("want Orbit's PostToolUse group added once, got %+v", post)
	}
	if _, err := os.Stat(path + ".orbit-backup"); err != nil {
		t.Fatalf("an existing settings file must be backed up: %v", err)
	}
}

func TestInstallClaude_IsIdempotentAndReplacesAnOlderHook(t *testing.T) {
	path := writeSettings(t, userClaudeSettings)
	if _, err := InstallClaude(path, testClaudeExe); err != nil {
		t.Fatal(err)
	}
	if changed, err := InstallClaude(path, testClaudeExe); err != nil || changed {
		t.Fatalf("a second identical install must change nothing: changed=%v err=%v", changed, err)
	}
	if changed, err := InstallClaude(path, `D:\orbit-dev.exe`, "--data-dir", `D:\data`); err != nil || !changed {
		t.Fatalf("a new command must be written: changed=%v err=%v", changed, err)
	}
	for event, groups := range readClaudeHooks(t, path) {
		orbit := orbitGroups(groups)
		if len(orbit) != 1 || orbit[0].Hooks[0].Command != `D:\orbit-dev.exe` {
			t.Fatalf("%s: want only the new Orbit hook, got %+v", event, orbit)
		}
	}
}

func TestUninstallClaude_RemovesOnlyOrbit(t *testing.T) {
	path := writeSettings(t, userClaudeSettings)
	if _, err := InstallClaude(path, testClaudeExe); err != nil {
		t.Fatal(err)
	}
	if changed, err := UninstallClaude(path); err != nil || !changed {
		t.Fatalf("UninstallClaude: changed=%v err=%v", changed, err)
	}
	hooks := readClaudeHooks(t, path)
	if len(hooks) != 1 || len(hooks["PostToolUse"]) != 2 || len(orbitGroups(hooks["PostToolUse"])) != 0 {
		t.Fatalf("only the user's two PostToolUse hooks must remain, got %+v", hooks)
	}
	if changed, err := UninstallClaude(path); err != nil || changed {
		t.Fatalf("a second uninstall must change nothing: changed=%v err=%v", changed, err)
	}
}

func TestUninstallClaude_DropsTheHooksSettingOnlyOrbitUsed(t *testing.T) {
	path := writeSettings(t, `{"theme": "dark"}`)
	if _, err := InstallClaude(path, testClaudeExe); err != nil {
		t.Fatal(err)
	}
	if _, err := UninstallClaude(path); err != nil {
		t.Fatal(err)
	}
	if got := readJSON(t, path); len(got) != 1 || got["theme"] != "dark" {
		t.Fatalf("want the file back to its settings without hooks, got %v", got)
	}
	// The user's own empty hooks setting is theirs: nothing to remove.
	empty := writeSettings(t, `{"hooks": {}}`)
	if changed, err := UninstallClaude(empty); err != nil || changed {
		t.Fatalf("an empty hooks setting must be left alone: changed=%v err=%v", changed, err)
	}
}

func TestUninstallClaude_KeepsAUserHandlerSharingOrbitsGroup(t *testing.T) {
	path := writeSettings(t, `{"hooks": {"Stop": [{"hooks": [
		{"type": "command", "command": "notify.exe"},
		{"type": "command", "command": "C:\\Orbit\\orbit.exe", "args": ["hook", "claude"]}
	]}]}}`)
	if changed, err := UninstallClaude(path); err != nil || !changed {
		t.Fatalf("UninstallClaude: changed=%v err=%v", changed, err)
	}
	stop := readClaudeHooks(t, path)["Stop"]
	if len(stop) != 1 || len(stop[0].Hooks) != 1 || stop[0].Hooks[0].Command != "notify.exe" {
		t.Fatalf("the user's handler must stay in its group, got %+v", stop)
	}
}

func TestInstallClaude_LeavesABrokenFileAlone(t *testing.T) {
	for name, content := range map[string]string{
		"not JSON":          `{"theme": `,
		"hooks not object":  `{"hooks": []}`,
		"event not list":    `{"hooks": {"Stop": {"command": "x"}}}`,
		"hooks set to null": `{"hooks": null}`,
	} {
		path := writeSettings(t, content)
		if _, err := InstallClaude(path, testClaudeExe); err == nil {
			t.Errorf("%s: want an error", name)
		}
		if data, _ := os.ReadFile(path); string(data) != content {
			t.Errorf("%s: the file must stay as it was, got %s", name, data)
		}
	}
}

func TestIsOrbitClaudeHandler(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"type":"command","command":"C:\\Orbit\\orbit.exe","args":["hook","claude"]}`: true,
		`{"type":"command","command":"orbit.exe hook claude --data-dir C:\\data"}`:     true,
		`{"type":"command","command":"python hook.py","args":["hook","agy"]}`:          false,
		`{"type":"command","command":"python C:/hooks/lint.py"}`:            false,
		`{"type":"command","command":"orbit.exe","args":["hook"]}`:                     false,
		`not json`: false,
	} {
		if got := isOrbitClaudeHandler(json.RawMessage(raw)); got != want {
			t.Errorf("isOrbitClaudeHandler(%s) = %v, want %v", raw, got, want)
		}
	}
}
