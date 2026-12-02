package mcp

import (
	"strings"
	"testing"
)

func TestNoteToolsDispatch(t *testing.T) {
	// Each note tool is dispatched and validates its required arguments before calling Orbit (a call
	// would reach the daemon configured on this machine).
	for _, tool := range NoteTools {
		if tool.Name == "list_notes" {
			continue // no required argument: it would call the daemon
		}
		_, err := ExecuteTool(tool.Name, map[string]interface{}{})
		if err == nil || strings.Contains(err.Error(), "herramienta desconocida") {
			t.Errorf("%s: err = %v, want a missing-argument error", tool.Name, err)
		}
	}
	for name, args := range map[string]map[string]interface{}{
		"save_note":   {"title": "Solo título", "body": "  "},
		"append_note": {"text": "texto sin destino"},
	} {
		if _, err := ExecuteTool(name, args); err == nil {
			t.Errorf("%s(%v) must fail before calling Orbit", name, args)
		}
	}
}

func TestNoteTagsArg(t *testing.T) {
	got := noteTagsArg(map[string]interface{}{"tags": []interface{}{" antigravity ", "", 3, "cuota"}})
	if strings.Join(got, ",") != "antigravity,cuota" {
		t.Errorf("list = %v", got)
	}
	got = noteTagsArg(map[string]interface{}{"tags": "git, ,comandos"})
	if strings.Join(got, ",") != "git,comandos" {
		t.Errorf("comma string = %v", got)
	}
	if got = noteTagsArg(map[string]interface{}{}); got != nil {
		t.Errorf("missing = %v", got)
	}
}

func TestNoteFormatting(t *testing.T) {
	if got := formatNoteTags([]string{"a", "b"}); got != "#a #b" {
		t.Errorf("tags = %q", got)
	}
	if got := formatNoteTags(nil); got != "sin etiquetas" {
		t.Errorf("no tags = %q", got)
	}
	if got := formatNoteTime("no es fecha"); got != "no es fecha" {
		t.Errorf("bad time = %q", got)
	}
	if got := formatNoteTime("2026-12-02T16:40:00Z"); len(got) != len("2006-01-02 15:04") {
		t.Errorf("time = %q", got)
	}
	if got := notePath("a b/c"); got != "/api/notes/a%20b%2Fc" {
		t.Errorf("path = %q", got)
	}
}
