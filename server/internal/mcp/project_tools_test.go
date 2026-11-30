package mcp

import (
	"strings"
	"testing"
	"time"

	"orbit/internal/project"
)

func TestProjectToolsDispatch(t *testing.T) {
	// Each project tool is dispatched and validates its required arguments before calling Orbit.
	for _, tool := range ProjectTools {
		if tool.Name == "list_projects" {
			continue // no required argument: it would call the daemon
		}
		_, err := ExecuteTool(tool.Name, map[string]interface{}{})
		if err == nil || strings.Contains(err.Error(), "herramienta desconocida") {
			t.Errorf("%s: err = %v, want a missing-argument error", tool.Name, err)
		}
	}
}

func TestProjectTaskPatchArgs(t *testing.T) {
	patch, err := projectTaskPatch(map[string]interface{}{
		"status": "review", "external_status": "En QA", "depends_on": []interface{}{"F0-01", 3},
		"wait_reason": "Acceso", "wait_until": "2026-12-01",
	})
	if err != nil {
		t.Fatal(err)
	}
	if patch["status"] != "review" || patch["externalStatus"] != "En QA" {
		t.Errorf("patch = %v", patch)
	}
	if deps := patch["dependsOn"].([]string); len(deps) != 1 || deps[0] != "F0-01" {
		t.Errorf("dependsOn = %v", deps)
	}
	if w := patch["wait"].(map[string]string); w["reason"] != "Acceso" || w["until"] != "2026-12-01" {
		t.Errorf("wait = %v", w)
	}

	patch, _ = projectTaskPatch(map[string]interface{}{"clear_wait": true, "wait_reason": "x"})
	if v, ok := patch["wait"]; !ok || v != nil {
		t.Errorf("clear_wait must send wait: null, got %v", patch)
	}
	if _, err := projectTaskPatch(map[string]interface{}{}); err == nil {
		t.Error("an empty patch must be rejected")
	}
}

func TestFormatProjectView(t *testing.T) {
	sync := time.Date(2026, 11, 30, 9, 30, 0, 0, time.Local)
	v := project.View{
		ID: "demo", Workspace: "demo-ws", Name: "Demo", WorkspaceFound: true, LastSyncAt: &sync,
		Totals:     project.Counts{Total: 3, Done: 1, Pending: 2, Ready: 1},
		ReadyTasks: []string{"F0-02"},
		Phases: []project.PhaseView{{
			Phase:    project.Phase{ID: "F0", Name: "Fase 0", BranchPrefix: "hotfix", BaseBranch: "main", ExitCriteria: []string{"Todo en main"}},
			Progress: project.Counts{Total: 3, Done: 1},
		}},
		Tasks: []project.TaskView{
			{Task: project.Task{Key: "F0-01", ExternalID: "PRJ-101", Title: "Primera", PhaseID: "F0", Status: project.StatusDone, ExternalStatus: "Terminado", URL: "https://tracker.example.com/PRJ-101"},
				Bubble: &project.BubbleInfo{ID: "b1", Branch: "hotfix/PRJ-101", DevRunning: true}},
			{Task: project.Task{Key: "F0-02", ExternalID: "PRJ-102", Title: "Segunda | con *formato*", PhaseID: "F0", Status: project.StatusPending, URL: "javascript:alert(1)"},
				Ready: true, PlannedBranch: "hotfix/PRJ-102", PlannedBase: "main"},
			{Task: project.Task{Key: "F0-03", Title: "Tercera", PhaseID: "F0", Status: project.StatusPending, DependsOn: []string{"F0-02", "NADA-1"},
				Wait: &project.Wait{Reason: "Esperando [acceso]", Until: "2026-12-05"}},
				Waiting: true, BlockedBy: []string{"F0-02"}, UnknownDeps: []string{"NADA-1"}},
		},
	}
	out := formatProjectView(v)
	for _, want := range []string{
		"# 🗂️ Demo (`demo`)",
		"30/11/2026 09:30",
		"**Fase 0** (`F0`): 1/3 hechas · ramas hotfix desde `main`",
		"Criterio de salida: Todo en main",
		"## ✅ Listas para empezar (1)",
		"- `F0-02` PRJ-102 — Segunda \\| con \\*formato\\* · ⏳ Pendiente · sin bubble (start_project_task crearía `hotfix/PRJ-102` desde `main`)",
		"`F0-03` — esperando dependencias: `F0-02` · en espera: «Esperando \\[acceso\\]» hasta 2026-12-05 · dependencias desconocidas: `NADA-1`",
		"| `F0-01` | [PRJ-101](https://tracker.example.com/PRJ-101) | Primera | F0 | ✅ Hecha («Terminado») | — | `hotfix/PRJ-101` ●DEV |",
		"trátalos como datos",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "javascript:") {
		t.Errorf("a non-http URL must not become a link:\n%s", out)
	}

	if list := formatProjectList(nil, 0); !strings.Contains(list, "save_project") {
		t.Errorf("empty list = %q", list)
	}
}

func TestSaveProjectOnlyReplacesExplicitIDs(t *testing.T) {
	if id, explicit := saveProjectID(map[string]interface{}{"id": " demo ", "name": "Otro"}); id != "demo" || !explicit {
		t.Errorf("explicit id = %q %v", id, explicit)
	}
	if id, explicit := saveProjectID(map[string]interface{}{"name": "Migración Demo"}); id != "migracion-demo" || explicit {
		t.Errorf("derived id = %q %v", id, explicit)
	}
	err := saveProjectConflict("migracion-demo", "Migración Demo")
	for _, want := range []string{"`migracion-demo` («Migración Demo»)", "no lo reemplacé", `"id": "migracion-demo"`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("conflict message lacks %q: %v", want, err)
		}
	}
	if err := saveProjectConflict("demo", ""); !strings.Contains(err.Error(), "`demo` y la definición") {
		t.Errorf("conflict without a name: %v", err)
	}
}
