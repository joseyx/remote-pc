package agenthook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// HookName is the key of Orbit's entry in a hooks file.
const HookName = "orbit"

// hookTimeoutSeconds is the most the CLI waits for Orbit's hook. The hook itself gives up on the
// daemon after 1.5 s, so this only matters if the process cannot start.
const hookTimeoutSeconds = 5

// AgyGlobalHooksPath is Antigravity CLI's global hooks file. Hooks written in its settings.json
// are not loaded, so Orbit uses this file.
func AgyGlobalHooksPath(home string) string {
	return filepath.Join(home, ".gemini", "config", "hooks.json")
}

// AgyHookCommand builds the command Antigravity runs for Orbit's hook: through cmd.exe on Windows,
// as its docs state, and presumably through sh elsewhere. Paths are quoted for that shell because
// they may contain spaces or shell characters.
func AgyHookCommand(exePath string, extraArgs ...string) string {
	return agyHookCommandFor(runtime.GOOS, exePath, extraArgs...)
}

func agyHookCommandFor(goos, exePath string, extraArgs ...string) string {
	parts := []string{quoteArgFor(goos, exePath), "hook", AgentAgy}
	for _, a := range extraArgs {
		parts = append(parts, quoteArgFor(goos, a))
	}
	return strings.Join(parts, " ")
}

// quoteArgFor quotes s for the shell that runs hook commands on goos. A plain path is left as is.
func quoteArgFor(goos, s string) string {
	if goos == "windows" {
		if s != "" && !strings.ContainsAny(s, " \t\"&|<>^()") {
			return s
		}
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	// POSIX sh: nothing inside single quotes is special; a single quote is written as '\''.
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_./:=@%+,-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// agyEntry is Orbit's hook entry for Antigravity CLI: the turn and tool events Orbit follows, each
// running command. PreInvocation marks each new model call, which is how Orbit sees an agent go back
// to work after a turn ended; PostInvocation is skipped to spare a process per model call.
func agyEntry(command string) map[string]any {
	handler := func() []any {
		return []any{map[string]any{"type": "command", "command": command, "timeout": hookTimeoutSeconds}}
	}
	toolGroup := func() []any {
		return []any{map[string]any{"matcher": ".*", "hooks": handler()}}
	}
	return map[string]any{
		"enabled":       true,
		"SessionStart":  handler(),
		"PreInvocation": handler(),
		"PreToolUse":    toolGroup(),
		"PostToolUse":   toolGroup(),
		"Stop":          handler(),
	}
}

// InstallAgy writes Orbit's entry into the hooks file at path, creating the file if needed and
// leaving every other hook, and the order of the entries, as it was. Before the first change to an
// existing file it saves a copy next to it as hooks.json.orbit-backup. It reports whether the file
// changed. An empty file (or one holding only whitespace) counts as having no hooks, since there is
// nothing in it to lose; any other file that is not a valid JSON object is left alone and reported
// as an error.
func InstallAgy(path, command string) (bool, error) {
	entry, err := json.Marshal(agyEntry(command))
	if err != nil {
		return false, err
	}
	return updateHooksFile(path, func(obj *orderedObject) (bool, error) {
		return obj.set(HookName, entry), nil
	})
}

// UninstallAgy removes Orbit's entry from the hooks file at path and reports whether it was there.
func UninstallAgy(path string) (bool, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return updateHooksFile(path, func(obj *orderedObject) (bool, error) {
		return obj.remove(HookName), nil
	})
}

// updateHooksFile applies change to the JSON object in the file at path and writes it back
// atomically if change reports a change. A change that fails leaves the file as it was.
func updateHooksFile(path string, change func(*orderedObject) (bool, error)) (bool, error) {
	original, err := os.ReadFile(path)
	existed := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	obj, err := parseOrderedObject(original)
	if err != nil {
		return false, fmt.Errorf("%s no es un JSON válido; no se modificó: %w", path, err)
	}
	changed, err := change(obj)
	if err != nil {
		return false, fmt.Errorf("%s: %w; no se modificó", path, err)
	}
	if !changed {
		return false, nil
	}
	out, err := obj.marshalIndent()
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	if existed {
		// The backup is private: the file may hold settings its owner keeps from other users.
		backup := path + ".orbit-backup"
		_, err := os.Stat(backup)
		switch {
		case errors.Is(err, os.ErrNotExist):
			if err := os.WriteFile(backup, original, 0o600); err != nil {
				return false, fmt.Errorf("no se pudo respaldar %s: %w", path, err)
			}
		case err != nil:
			return false, fmt.Errorf("no se pudo revisar el respaldo de %s; no se modificó: %w", path, err)
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hooks-*.json")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	_, writeErr := tmp.Write(out)
	closeErr := tmp.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(tmpName)
		return false, errors.Join(writeErr, closeErr)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return false, err
	}
	return true, nil
}

// orderedObject is a JSON object whose keys keep their order, so rewriting a hooks file leaves the
// user's entries where they were.
type orderedObject struct {
	keys   []string
	values map[string]json.RawMessage
}

func parseOrderedObject(data []byte) (*orderedObject, error) {
	obj := &orderedObject{values: map[string]json.RawMessage{}}
	if len(bytes.TrimSpace(data)) == 0 {
		return obj, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("se esperaba un objeto JSON")
	}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, errors.New("clave JSON inválida")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, err
		}
		if _, dup := obj.values[key]; !dup {
			obj.keys = append(obj.keys, key)
		}
		obj.values[key] = val
	}
	if _, err := dec.Token(); err != nil { // closing brace
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("contenido extra después del objeto JSON")
	}
	return obj, nil
}

// set stores val under key, appending the key if it is new. It reports whether anything changed.
func (o *orderedObject) set(key string, val json.RawMessage) bool {
	if old, ok := o.values[key]; ok {
		if jsonEqual(old, val) {
			return false
		}
	} else {
		o.keys = append(o.keys, key)
	}
	o.values[key] = val
	return true
}

func (o *orderedObject) remove(key string) bool {
	if _, ok := o.values[key]; !ok {
		return false
	}
	delete(o.values, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
	return true
}

func (o *orderedObject) marshalIndent() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		buf.Write(kb)
		buf.WriteByte(':')
		buf.Write(o.values[k])
	}
	buf.WriteByte('}')
	var out bytes.Buffer
	if err := json.Indent(&out, buf.Bytes(), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func jsonEqual(a, b json.RawMessage) bool {
	var va, vb any
	if json.Unmarshal(a, &va) != nil || json.Unmarshal(b, &vb) != nil {
		return false
	}
	ja, _ := json.Marshal(va)
	jb, _ := json.Marshal(vb)
	return bytes.Equal(ja, jb)
}
