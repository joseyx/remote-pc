package agenthook

import (
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ClaudeSettingsPath is Claude Code's user settings file, where its hooks live: configDir is
// CLAUDE_CONFIG_DIR when set, otherwise "" for ~/.claude.
func ClaudeSettingsPath(home, configDir string) string {
	if configDir != "" {
		return filepath.Join(configDir, "settings.json")
	}
	return filepath.Join(home, ".claude", "settings.json")
}

// claudeEvents are the Claude Code events Orbit follows, each with its matcher ("" for none).
// PermissionRequest fires as a permission dialog opens; the permission_prompt notification only
// after it waited about six seconds, so it is a fallback. SessionEnd is left out: its hooks share a
// 1.5 s budget, and a Claude terminal that exits is offline anyway.
var claudeEvents = []struct{ event, matcher string }{
	{"SessionStart", ""},
	{"UserPromptSubmit", ""},
	{"PreToolUse", "*"},
	{"PermissionRequest", "*"},
	{"PostToolUse", "*"},
	{"PostToolUseFailure", "*"},
	{"Notification", "permission_prompt|elicitation_dialog"},
	{"Stop", ""},
	{"StopFailure", ""},
	{"Interrupt", ""},
}

// claudeHandler is Orbit's hook handler for Claude Code, in exec form: Claude runs command with
// args and no shell, so a Windows path needs no quoting for Git Bash or PowerShell.
type claudeHandler struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Timeout int      `json:"timeout"`
}

type claudeGroup struct {
	Matcher string          `json:"matcher,omitempty"`
	Hooks   []claudeHandler `json:"hooks"`
}

func newClaudeHandler(exePath string, extraArgs []string) claudeHandler {
	args := append([]string{"hook", AgentClaude}, extraArgs...)
	return claudeHandler{Type: "command", Command: exePath, Args: args, Timeout: hookTimeoutSeconds}
}

// isOrbitClaudeHandler tells Orbit's handlers apart from the user's: an Orbit binary run with
// `hook claude`, in exec form or as one command line. The binary may sit at any path, so a
// reinstall also replaces the hook of an Orbit that moved.
func isOrbitClaudeHandler(raw json.RawMessage) bool {
	var h struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if json.Unmarshal(raw, &h) != nil {
		return false
	}
	exe, args := h.Command, h.Args
	if len(args) == 0 {
		exe, args = splitCommandLine(h.Command)
	}
	return isOrbitExe(exe) && len(args) >= 2 && args[0] == "hook" && args[1] == AgentClaude
}

// isOrbitExe reports whether path names one of Orbit's binaries: orbit, orbitw, a renamed copy
// such as orbit-dev or orbit-hook, or remotepc-server from before Orbit's rename. Another program
// whose name only starts with the same letters, such as orbital-mcp, is not Orbit.
func isOrbitExe(p string) bool {
	base := strings.ToLower(path.Base(strings.ReplaceAll(p, `\`, "/")))
	base = strings.TrimSuffix(base, ".exe")
	for _, name := range []string{"orbit", "orbitw", "remotepc"} {
		if base == name || strings.HasPrefix(base, name+"-") || strings.HasPrefix(base, name+"_") {
			return true
		}
	}
	return false
}

// splitCommandLine splits a hook command line into its program, which may be quoted, and the
// words after it.
func splitCommandLine(cmd string) (string, []string) {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return "", nil
	}
	if q := cmd[0]; q == '"' || q == '\'' {
		if end := strings.IndexByte(cmd[1:], q); end >= 0 {
			return cmd[1 : 1+end], strings.Fields(cmd[2+end:])
		}
	}
	f := strings.Fields(cmd)
	return f[0], f[1:]
}

// InstallClaude adds Orbit's hook to the Claude Code settings file at path, for every event in
// claudeEvents, running exePath with extraArgs after `hook claude`. The user's own hooks and every
// other setting are kept; an earlier Orbit hook is replaced. Like InstallAgy it backs the file up
// before its first change and reports whether the file changed.
func InstallClaude(path, exePath string, extraArgs ...string) (bool, error) {
	handler := newClaudeHandler(exePath, extraArgs)
	return updateHooksFile(path, func(settings *orderedObject) (bool, error) {
		return editClaudeHooks(settings, func(hooks *orderedObject) error {
			for _, e := range claudeEvents {
				group, err := json.Marshal(claudeGroup{Matcher: e.matcher, Hooks: []claudeHandler{handler}})
				if err != nil {
					return err
				}
				groups, err := groupList(hooks.values[e.event])
				if err != nil {
					return err
				}
				out, err := json.Marshal(append(groups, group))
				if err != nil {
					return err
				}
				hooks.set(e.event, out)
			}
			return nil
		})
	})
}

// UninstallClaude removes Orbit's hook from the Claude Code settings file at path and reports
// whether it was there. Events and the hooks setting are dropped when only Orbit used them.
func UninstallClaude(path string) (bool, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return updateHooksFile(path, func(settings *orderedObject) (bool, error) {
		return editClaudeHooks(settings, func(*orderedObject) error { return nil })
	})
}

// editClaudeHooks removes Orbit's handlers from the settings' hooks, lets add put new ones in and
// stores the result, reporting whether anything changed.
func editClaudeHooks(settings *orderedObject, add func(hooks *orderedObject) error) (bool, error) {
	original, had := settings.values["hooks"]
	hooks, err := parseOrderedObject(original)
	if err != nil {
		return false, errors.New(`"hooks" no es un objeto JSON válido`)
	}
	for _, event := range append([]string(nil), hooks.keys...) {
		kept, removed, err := withoutOrbit(hooks.values[event])
		if err != nil {
			return false, err
		}
		switch {
		case !removed:
		case len(kept) == 0:
			hooks.remove(event)
		default:
			out, err := json.Marshal(kept)
			if err != nil {
				return false, err
			}
			hooks.set(event, out)
		}
	}
	if err := add(hooks); err != nil {
		return false, err
	}
	if len(hooks.keys) == 0 {
		if !had || jsonEqual(original, json.RawMessage(`{}`)) {
			return false, nil // nothing was there, or the user's own empty hooks setting
		}
		return settings.remove("hooks"), nil // only Orbit's hooks were there
	}
	out, err := hooks.marshalIndent()
	if err != nil {
		return false, err
	}
	if had && jsonEqual(original, out) {
		return false, nil
	}
	return settings.set("hooks", out), nil
}

// groupList parses an event's list of matcher groups; a missing event has none.
func groupList(raw json.RawMessage) ([]json.RawMessage, error) {
	var groups []json.RawMessage
	if len(raw) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(raw, &groups); err != nil {
		return nil, errors.New(`un evento de "hooks" no es una lista`)
	}
	return groups, nil
}

// withoutOrbit drops Orbit's handlers from an event's groups, and any group left empty by that.
// Groups without Orbit handlers are kept byte for byte.
func withoutOrbit(raw json.RawMessage) (kept []json.RawMessage, removed bool, err error) {
	groups, err := groupList(raw)
	if err != nil {
		return nil, false, err
	}
	for _, g := range groups {
		group, err := parseOrderedObject(g)
		if err != nil {
			kept = append(kept, g) // not a group Orbit understands: leave it alone
			continue
		}
		var handlers []json.RawMessage
		if json.Unmarshal(group.values["hooks"], &handlers) != nil {
			kept = append(kept, g)
			continue
		}
		var others []json.RawMessage
		for _, h := range handlers {
			if isOrbitClaudeHandler(h) {
				removed = true
			} else {
				others = append(others, h)
			}
		}
		switch {
		case len(others) == len(handlers):
			kept = append(kept, g)
		case len(others) > 0:
			out, err := json.Marshal(others)
			if err != nil {
				return nil, false, err
			}
			group.set("hooks", out)
			b, err := group.marshalIndent()
			if err != nil {
				return nil, false, err
			}
			kept = append(kept, b)
		}
	}
	return kept, removed, nil
}
