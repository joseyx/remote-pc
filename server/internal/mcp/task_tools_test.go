package mcp

import (
	"reflect"
	"strings"
	"testing"
)

func TestTaskDocPatches(t *testing.T) {
	got := taskDocPatches(map[string]interface{}{
		"bubble_id":    "PRJ-7",
		"notes":        "Probé X",
		"append_notes": true,
		"criteria":     []interface{}{"Uno", "  ", 3, "Dos"},
		"description":  "## Contexto\nTexto",
	})
	if len(got) != 3 {
		t.Fatalf("patches = %+v", got)
	}
	if got[0].section != "description" || got[0].body["body"] != "## Contexto\nTexto" {
		t.Errorf("description patch = %+v", got[0])
	}
	if got[1].section != "criteria" || !reflect.DeepEqual(got[1].body["items"], []string{"Uno", "Dos"}) || got[1].label != "2 criterio(s)" {
		t.Errorf("criteria patch = %+v", got[1])
	}
	if got[2].section != "notes" || got[2].body["append"] != true || got[2].label != "nota agregada" {
		t.Errorf("notes patch = %+v", got[2])
	}

	// An explicit empty list clears the criteria; blank text fields are ignored.
	got = taskDocPatches(map[string]interface{}{"criteria": []interface{}{}, "description": "  ", "notes": ""})
	if len(got) != 1 || got[0].section != "criteria" || len(got[0].body["items"].([]string)) != 0 {
		t.Errorf("patches = %+v", got)
	}
}

func TestUpdateBubbleTaskWithoutChangesDoesNotCallOrbit(t *testing.T) {
	out, err := ExecuteTool("update_bubble_task", map[string]interface{}{"bubble_id": "PRJ-7"})
	if err != nil || !strings.Contains(out, "No hay nada que actualizar") {
		t.Errorf("out = %q, err = %v", out, err)
	}
}
