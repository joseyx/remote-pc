package project

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

// demoJSON is a generic project: two phases, an external dependency and a chain of tasks.
const demoJSON = `{
  "id": "demo",
  "workspace": "demo-ws",
  "name": "Demo",
  "url": "https://tracker.example.com/demo",
  "phases": [
    {"id": "F0", "name": "Fase 0", "branchPrefix": "hotfix", "baseBranch": "main", "exitCriteria": ["Todo en main"]},
    {"id": "F1", "name": "Fase 1"}
  ],
  "tasks": [
    {"key": "EXT-1", "externalId": "OTR-7", "title": "Dependencia de otro equipo", "external": true, "status": "in_progress"},
    {"key": "F0-01", "externalId": "PRJ-101", "title": "Primera", "phaseId": "F0", "status": "done"},
    {"key": "F0-02", "externalId": "PRJ-102", "title": "Segunda", "phaseId": "F0", "dependsOn": ["F0-01"]},
    {"key": "F0-03", "externalId": "PRJ-103", "title": "Tercera", "phaseId": "F0", "dependsOn": ["PRJ-102", "OTR-7"]},
    {"key": "F1-01", "title": "Sin ticket", "phaseId": "f1", "dependsOn": ["NADA-1"], "notes": "nota local"}
  ]
}`

func demoDef(t *testing.T) Definition {
	t.Helper()
	var def Definition
	if err := json.Unmarshal([]byte(demoJSON), &def); err != nil {
		t.Fatal(err)
	}
	return def
}

func newManager(t *testing.T) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	m, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	return m, dir
}

func findView(t *testing.T, v View, key string) TaskView {
	t.Helper()
	for _, tv := range v.Tasks {
		if tv.Key == key {
			return tv
		}
	}
	t.Fatalf("task %s not in view", key)
	return TaskView{}
}

func TestCreateValidatesDefinition(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(d *Definition)
		want   string
	}{
		{"duplicate key", func(d *Definition) { d.Tasks[3].Key = "f0-01" }, "repetido"},
		{"duplicate externalId", func(d *Definition) { d.Tasks[2].ExternalID = "prj-101" }, "repetido"},
		{"key equals another externalId", func(d *Definition) { d.Tasks[4].Key = "PRJ-102" }, "repetido"},
		{"unknown phase", func(d *Definition) { d.Tasks[2].PhaseID = "F9" }, "no existe"},
		{"missing phase", func(d *Definition) { d.Tasks[2].PhaseID = "" }, "no tiene phaseId"},
		{"external with phase", func(d *Definition) { d.Tasks[0].PhaseID = "F0" }, "externa"},
		{"bad status", func(d *Definition) { d.Tasks[2].Status = "hecho" }, "estado inválido"},
		{"bad until", func(d *Definition) { d.Tasks[2].Wait = &Wait{Reason: "x", Until: "30/11/2026"} }, "YYYY-MM-DD"},
		{"bad url", func(d *Definition) { d.Tasks[2].URL = "javascript:alert(1)" }, "URL"},
		{"self dependency", func(d *Definition) { d.Tasks[2].DependsOn = []string{"F0-02"} }, "sí misma"},
		{"bad branch prefix", func(d *Definition) { d.Phases[0].BranchPrefix = "bugfix" }, "branchPrefix"},
		{"bad base branch", func(d *Definition) { d.Phases[0].BaseBranch = "-x" }, "baseBranch"},
		{"bad key", func(d *Definition) { d.Tasks[2].Key = "F0 02" }, "clave de tarea inválida"},
		{"duplicate phase", func(d *Definition) { d.Phases[1].ID = "f0" }, "repetida"},
		{"no workspace", func(d *Definition) { d.Workspace = " " }, "workspace"},
		{"bad id", func(d *Definition) { d.ID = "Demo Uno" }, "ID de proyecto"},
		{"hotfix without base", func(d *Definition) { d.Phases[0].BaseBranch = "" }, "no indica 'baseBranch'"},
		{"short key without externalId", func(d *Definition) { d.Tasks[4].Key = "X1" }, "demasiado corta"},
		{"dependency cycle", func(d *Definition) { d.Tasks[1].DependsOn = []string{"PRJ-103"} }, "ciclo: F0-01 → F0-03 → F0-02 → F0-01"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, _ := newManager(t)
			def := demoDef(t)
			c.mutate(&def)
			_, err := m.Create(def, t0)
			var ve *ValidationError
			if !errors.As(err, &ve) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want a validation error containing %q", err, c.want)
			}
			if len(m.List()) != 0 {
				t.Fatal("an invalid definition must not be stored")
			}
		})
	}
}

func TestCreateNormalizesAndRejectsDuplicates(t *testing.T) {
	m, _ := newManager(t)
	def := demoDef(t)
	def.ID = ""
	def.Name = "Migración Ñandú 2"
	p, err := m.Create(def, t0)
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "migracion-nandu-2" {
		t.Errorf("slug = %q", p.ID)
	}
	if f1, _ := p.FindTask("F1-01"); f1.PhaseID != "F1" || f1.Status != StatusPending {
		t.Errorf("phase ID and default status must be normalized: %+v", f1)
	}
	if p.Phases[1].Order != 2 || p.Phases[1].Name != "Fase 1" {
		t.Errorf("phase order defaults to its position: %+v", p.Phases[1])
	}
	if _, err := m.Create(def, t0); !errors.Is(err, ErrExists) {
		t.Fatalf("second create = %v, want ErrExists", err)
	}
}

func TestStoreRoundTripIsAtomic(t *testing.T) {
	m, dir := newManager(t)
	changes := 0
	m.SetOnChange(func() { changes++ })
	if _, err := m.Create(demoDef(t), t0); err != nil {
		t.Fatal(err)
	}
	if changes != 1 {
		t.Errorf("onChange called %d times", changes)
	}
	if _, err := os.Stat(filepath.Join(dir, StoreFile+".tmp")); !os.IsNotExist(err) {
		t.Error("the temporary file must not be left behind")
	}
	raw, _ := os.ReadFile(filepath.Join(dir, StoreFile))
	var st storeState
	if err := json.Unmarshal(raw, &st); err != nil || st.Version != 1 || len(st.Projects) != 1 {
		t.Fatalf("file = %s (%v)", raw, err)
	}

	again, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := m.Get("demo")
	b, ok := again.Get("DEMO")
	if !ok || !reflect.DeepEqual(a.Tasks, b.Tasks) || !a.CreatedAt.Equal(b.CreatedAt) {
		t.Fatalf("reloaded project differs:\n%+v\n%+v", a, b)
	}

	// The copies handed out are independent from the stored state.
	a.Tasks[0].Title = "cambiado"
	if c, _ := m.Get("demo"); c.Tasks[0].Title == "cambiado" {
		t.Error("Get must return a copy")
	}

	if err := os.WriteFile(filepath.Join(dir, StoreFile), []byte("{roto"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewManager(dir); err == nil {
		t.Fatal("a corrupt file must be reported, not replaced")
	}
}

func TestReplacePreservesLocalFields(t *testing.T) {
	m, _ := newManager(t)
	if _, err := m.Create(demoDef(t), t0); err != nil {
		t.Fatal(err)
	}
	wait := `{"reason":"Esperando acceso","until":"2026-12-05"}`
	var patch TaskPatch
	_ = json.Unmarshal([]byte(`{"wait":`+wait+`,"notes":"ojo con X","status":"in_progress","externalStatus":"En curso"}`), &patch)
	if _, err := m.PatchTask("demo", "PRJ-102", patch, t0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Sync("demo", []SyncItem{{Key: "F0-03", Status: StatusBlocked}}, t0); err != nil {
		t.Fatal(err)
	}

	// Re-import the same definition (no wait/notes/status keys on F0-02): local fields survive.
	t1 := t0.Add(time.Hour)
	p, err := m.Replace("demo", demoDef(t), t1)
	if err != nil {
		t.Fatal(err)
	}
	f2, _ := p.FindTask("F0-02")
	if f2.Wait == nil || f2.Wait.Reason != "Esperando acceso" || f2.Notes != "ojo con X" {
		t.Errorf("wait/notes must be kept on re-import: %+v", f2)
	}
	if f2.Status != StatusInProgress || f2.ExternalStatus != "En curso" {
		t.Errorf("an omitted status keeps the current one: %+v", f2)
	}
	if !f2.UpdatedAt.Equal(t0) {
		t.Errorf("an unchanged task keeps its updatedAt: %v", f2.UpdatedAt)
	}
	if !p.CreatedAt.Equal(t0) || !p.UpdatedAt.Equal(t1) || p.LastSyncAt == nil || !p.LastSyncAt.Equal(t0) {
		t.Errorf("project timestamps: created %v updated %v sync %v", p.CreatedAt, p.UpdatedAt, p.LastSyncAt)
	}
	// F1-01 carries "notes" in the payload, so it is replaced as sent.
	if f1, _ := p.FindTask("F1-01"); f1.Notes != "nota local" {
		t.Errorf("notes = %q", f1.Notes)
	}

	// Explicit null / "" clear them; an explicit status wins.
	raw := strings.Replace(demoJSON, `"dependsOn": ["F0-01"]}`, `"dependsOn": ["F0-01"], "wait": null, "notes": "", "status": "pending"}`, 1)
	var def Definition
	if err := json.Unmarshal([]byte(raw), &def); err != nil {
		t.Fatal(err)
	}
	p, err = m.Replace("demo", def, t1)
	if err != nil {
		t.Fatal(err)
	}
	if f2, _ = p.FindTask("F0-02"); f2.Wait != nil || f2.Notes != "" || f2.Status != StatusPending {
		t.Errorf("explicit values must win: %+v", f2)
	}

	def.ID = "otro"
	if _, err := m.Replace("demo", def, t1); err == nil {
		t.Error("a body ID different from the path must be rejected")
	}
	def.ID = ""
	if _, err := m.Replace("nope", def, t1); !errors.Is(err, ErrNotFound) {
		t.Errorf("replace unknown = %v", err)
	}
}

func TestReadinessWaitsAndExternalDeps(t *testing.T) {
	m, _ := newManager(t)
	p, err := m.Create(demoDef(t), t0)
	if err != nil {
		t.Fatal(err)
	}
	today := "2026-11-30"
	v := Compute(p, ViewOptions{Today: today})

	if f2 := findView(t, v, "F0-02"); !f2.Ready || len(f2.BlockedBy) != 0 {
		t.Errorf("F0-02 depends only on a done task: %+v", f2)
	}
	f3 := findView(t, v, "F0-03")
	if f3.Ready || !reflect.DeepEqual(f3.BlockedBy, []string{"F0-02", "EXT-1"}) {
		t.Errorf("F0-03 blockedBy = %v (deps by externalId resolve to keys)", f3.BlockedBy)
	}
	f1 := findView(t, v, "F1-01")
	if f1.Ready || len(f1.BlockedBy) != 0 || !reflect.DeepEqual(f1.UnknownDeps, []string{"NADA-1"}) {
		t.Errorf("an unknown dependency is reported and blocks the task: %+v", f1)
	}
	if ext := findView(t, v, "EXT-1"); ext.Ready {
		t.Error("external tasks are never ready")
	}
	if v.Totals.Total != 4 || v.Totals.Done != 1 || v.Totals.Ready != 1 || !reflect.DeepEqual(v.ReadyTasks, []string{"F0-02"}) {
		t.Errorf("totals = %+v ready = %v", v.Totals, v.ReadyTasks)
	}
	// Dropping the unknown dependency makes F1-01 ready.
	none := []string{}
	if p, err = m.PatchTask("demo", "F1-01", TaskPatch{DependsOn: &none}, t0); err != nil {
		t.Fatal(err)
	}
	if f1 = findView(t, Compute(p, ViewOptions{Today: today}), "F1-01"); !f1.Ready {
		t.Errorf("F1-01 without dependencies should be ready: %+v", f1)
	}
	if v.Phases[0].Progress.Total != 3 || v.Phases[0].Progress.Done != 1 || v.Phases[1].Progress.Total != 1 {
		t.Errorf("phase progress = %+v / %+v", v.Phases[0].Progress, v.Phases[1].Progress)
	}

	// Waits: none or until >= today hold the task; an expired one does not.
	for _, c := range []struct {
		wait    string
		waiting bool
	}{
		{`{"reason":"Sin fecha"}`, true},
		{`{"reason":"Hoy","until":"2026-11-30"}`, true},
		{`{"reason":"Mañana","until":"2026-12-01"}`, true},
		{`{"reason":"Vencida","until":"2026-11-29"}`, false},
	} {
		var patch TaskPatch
		_ = json.Unmarshal([]byte(`{"wait":`+c.wait+`}`), &patch)
		p, err = m.PatchTask("demo", "F0-02", patch, t0)
		if err != nil {
			t.Fatal(err)
		}
		f2 := findView(t, Compute(p, ViewOptions{Today: today}), "F0-02")
		if f2.Waiting != c.waiting || f2.Ready == c.waiting {
			t.Errorf("wait %s: waiting=%v ready=%v", c.wait, f2.Waiting, f2.Ready)
		}
	}

	// The external dependency and F0-02 done: F0-03 becomes ready.
	if _, _, err := m.Sync("demo", []SyncItem{{ExternalID: "OTR-7", Status: StatusDone}, {Key: "F0-02", Status: StatusDone}}, t0); err != nil {
		t.Fatal(err)
	}
	p, _ = m.Get("demo")
	if f3 := findView(t, Compute(p, ViewOptions{Today: today}), "F0-03"); !f3.Ready {
		t.Errorf("F0-03 should be ready now: %+v", f3)
	}
}

func TestContainsTokenBoundaries(t *testing.T) {
	cases := []struct {
		s, token string
		want     bool
	}{
		{"hotfix/PRJ-101", "PRJ-101", true},
		{"hotfix/prj-101-PRJ-205", "PRJ-101", true},
		{"hotfix/PRJ-101-PRJ-205", "PRJ-205", true},
		{"feature/PRJ-1010", "PRJ-101", false},
		{"feature/XPRJ-101", "PRJ-101", false},
		{"PRJ-101", "prj-101", true},
		{"PRJ-1010 PRJ-101", "PRJ-101", true},
		{"main", "PRJ-101", false},
		{"", "PRJ-101", false},
	}
	for _, c := range cases {
		if got := ContainsToken(c.s, c.token); got != c.want {
			t.Errorf("ContainsToken(%q, %q) = %v", c.s, c.token, got)
		}
	}
}

func TestMatchBubbleAndPlannedBranch(t *testing.T) {
	m, _ := newManager(t)
	p, err := m.Create(demoDef(t), t0)
	if err != nil {
		t.Fatal(err)
	}
	bubbles := []BubbleInfo{
		{ID: "ws-root", Name: "Demo", Branch: "main"},
		{ID: "ws-hotfix-prj-1010", Name: "hotfix-PRJ-1010", Branch: "hotfix/PRJ-1010", IsWorktree: true},
		{ID: "ws-hotfix-prj-101", Name: "hotfix-PRJ-101-PRJ-205", Branch: "hotfix/PRJ-101-PRJ-205", IsWorktree: true, DevRunning: true},
		{ID: "ws-renamed", Name: "Arreglo F1-01", Branch: "otra-rama", IsWorktree: true},
	}
	plan := func(id string, ph Phase) (string, string) { return ph.BranchPrefix + "/" + id, ph.BaseBranch }
	v := Compute(p, ViewOptions{Today: "2026-11-30", Bubbles: bubbles, WorkspaceFound: true, Plan: plan})

	if b := findView(t, v, "F0-01").Bubble; b == nil || b.ID != "ws-hotfix-prj-101" || !b.DevRunning {
		t.Errorf("F0-01 bubble = %+v", b)
	}
	f2 := findView(t, v, "F0-02")
	if f2.Bubble != nil || f2.PlannedBranch != "hotfix/PRJ-102" || f2.PlannedBase != "main" {
		t.Errorf("F0-02: bubble %+v planned %q from %q", f2.Bubble, f2.PlannedBranch, f2.PlannedBase)
	}
	// Without an externalId only a branch ending in exactly "/<key>" counts: a name or a longer
	// branch that merely contains the key does not.
	if b := findView(t, v, "F1-01").Bubble; b != nil {
		t.Errorf("a key in the bubble name alone must not match: %+v", b)
	}
	if ext := findView(t, v, "EXT-1"); ext.Bubble != nil || ext.PlannedBranch != "" {
		t.Errorf("external tasks get no bubble: %+v", ext)
	}
	f1 := findView(t, v, "F1-01")
	if f1.PlannedBranch != "/F1-01" || f1.Bubble != nil {
		t.Errorf("F1-01 planned %q bubble %+v", f1.PlannedBranch, f1.Bubble)
	}

	// A task with a matched bubble has started: it is no longer ready, even while pending.
	bubbles = append(bubbles, BubbleInfo{ID: "ws-prj-102", Name: "x", Branch: "hotfix/PRJ-102", IsWorktree: true})
	v = Compute(p, ViewOptions{Today: "2026-11-30", Bubbles: bubbles, WorkspaceFound: true, Plan: plan})
	if f2 = findView(t, v, "F0-02"); f2.Bubble == nil || f2.Ready || f2.Status != StatusPending {
		t.Errorf("F0-02 with a bubble: %+v", f2)
	}
}

func TestMatchTaskBubbleByKey(t *testing.T) {
	keyOnly := Task{Key: "F0-01"}
	cases := []struct {
		branch string
		want   bool
	}{
		{"F0-01", true},
		{"hotfix/F0-01", true},
		{"feature/f0-01", true},
		{"hotfix/F0-01-otro", false}, // another task of another project
		{"hotfix/PRJ-F0-01", false},
		{"F0-01/x", false},
		{"main", false},
	}
	for _, c := range cases {
		got := MatchTaskBubble(keyOnly, []BubbleInfo{{ID: "b", Name: "F0-01", Branch: c.branch}}) != nil
		if got != c.want {
			t.Errorf("key F0-01 vs branch %q = %v, want %v", c.branch, got, c.want)
		}
	}
	// A worktree wins over the repository root on the same branch name.
	b := MatchTaskBubble(keyOnly, []BubbleInfo{{ID: "a-root", Branch: "F0-01"}, {ID: "z-wt", Branch: "x/F0-01", IsWorktree: true}})
	if b == nil || b.ID != "z-wt" {
		t.Errorf("worktree preference = %+v", b)
	}
	// With an externalId the ticket is matched as a whole word, as before.
	if MatchTaskBubble(Task{Key: "F0-01", ExternalID: "PRJ-101"}, []BubbleInfo{{ID: "b", Branch: "hotfix/PRJ-101-PRJ-205"}}) == nil {
		t.Error("an externalId must match as a whole word")
	}
}

func TestSyncResults(t *testing.T) {
	m, _ := newManager(t)
	if _, err := m.Create(demoDef(t), t0); err != nil {
		t.Fatal(err)
	}
	label := "En revisión"
	title := "Segunda (renombrada)"
	badURL := "ftp://x"
	t1 := t0.Add(2 * time.Hour)
	p, res, err := m.Sync("demo", []SyncItem{
		{ExternalID: "prj-102", Status: "Review", ExternalStatus: &label, Title: &title},
		{Key: "F0-03", Status: "terminado"},
		{Key: "NOPE-9", Status: StatusDone},
		{},
		{Key: "F1-01", URL: &badURL},
		{Key: "F0-01", Status: StatusDone},
	}, t1)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{SyncUpdated, SyncInvalid, SyncNotFound, SyncInvalid, SyncInvalid, SyncUpdated}
	for i, r := range res {
		if r.Result != want[i] {
			t.Errorf("item %d (%s) = %s (%s), want %s", i, r.Ref, r.Result, r.Error, want[i])
		}
	}
	if res[0].Key != "F0-02" {
		t.Errorf("externalId resolves to the key: %+v", res[0])
	}
	f2, _ := p.FindTask("F0-02")
	if f2.Status != StatusReview || f2.ExternalStatus != label || f2.Title != title || !f2.UpdatedAt.Equal(t1) {
		t.Errorf("F0-02 = %+v", f2)
	}
	if f1, _ := p.FindTask("F0-01"); !f1.UpdatedAt.Equal(t0) {
		t.Errorf("an item without changes keeps updatedAt: %v", f1.UpdatedAt)
	}
	if p.LastSyncAt == nil || !p.LastSyncAt.Equal(t1) {
		t.Errorf("lastSyncAt = %v", p.LastSyncAt)
	}
	if _, _, err := m.Sync("nope", nil, t1); !errors.Is(err, ErrNotFound) {
		t.Errorf("sync unknown project = %v", err)
	}
}

func TestPatchTask(t *testing.T) {
	m, _ := newManager(t)
	if _, err := m.Create(demoDef(t), t0); err != nil {
		t.Fatal(err)
	}
	var patch TaskPatch
	_ = json.Unmarshal([]byte(`{"wait":{"reason":"QA","until":"2026-12-02"},"dependsOn":["F0-01","F0-01",""],"priority":"P1"}`), &patch)
	p, err := m.PatchTask("demo", "f0-03", patch, t0)
	if err != nil {
		t.Fatal(err)
	}
	f3, _ := p.FindTask("F0-03")
	if f3.Wait == nil || f3.Wait.Until != "2026-12-02" || !reflect.DeepEqual(f3.DependsOn, []string{"F0-01"}) || f3.Priority != "P1" {
		t.Errorf("F0-03 = %+v", f3)
	}

	// Fields not in the patch stay; "wait": null clears the wait.
	patch = TaskPatch{}
	_ = json.Unmarshal([]byte(`{"wait":null}`), &patch)
	if !patch.ClearWait {
		t.Fatal("null wait must set ClearWait")
	}
	p, err = m.PatchTask("demo", "F0-03", patch, t0)
	if err != nil {
		t.Fatal(err)
	}
	if f3, _ = p.FindTask("F0-03"); f3.Wait != nil || f3.Priority != "P1" {
		t.Errorf("F0-03 = %+v", f3)
	}

	bad := StatusDone + "x"
	if _, err := m.PatchTask("demo", "F0-03", TaskPatch{Status: &bad}, t0); err == nil {
		t.Error("an invalid status must be rejected")
	}
	if _, err := m.PatchTask("demo", "NOPE", TaskPatch{}, t0); !errors.Is(err, ErrTaskNotFound) {
		t.Errorf("patch unknown task = %v", err)
	}
	if err := m.Delete("demo"); err != nil || len(m.List()) != 0 {
		t.Fatalf("delete = %v", err)
	}
	if err := m.Delete("demo"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice = %v", err)
	}
}

func TestSummarize(t *testing.T) {
	m, _ := newManager(t)
	p, err := m.Create(demoDef(t), t0)
	if err != nil {
		t.Fatal(err)
	}
	s := Summarize(p, ViewOptions{Today: "2026-11-30"})
	if s.ID != "demo" || s.Phases != 2 || s.Totals.Ready != 1 || s.Totals.Total != 4 {
		t.Errorf("summary = %+v", s)
	}
}

func TestShortKeysAndCyclesOnPatch(t *testing.T) {
	m, _ := newManager(t)
	def := demoDef(t)
	def.Tasks[0].Key = "E"  // external: never names a branch
	def.Tasks[2].Key = "B2" // has an externalId (PRJ-102): the ticket names the branch
	def.Tasks[3].DependsOn = []string{"B2", "OTR-7"}
	if _, err := m.Create(def, t0); err != nil {
		t.Fatalf("short keys are fine with an externalId or on external tasks: %v", err)
	}
	// A patch that would close a loop is rejected and leaves the project as it was.
	deps := []string{"F0-03"}
	_, err := m.PatchTask("demo", "B2", TaskPatch{DependsOn: &deps}, t0)
	var ve *ValidationError
	if !errors.As(err, &ve) || !strings.Contains(err.Error(), "ciclo") || !strings.Contains(err.Error(), "B2") {
		t.Fatalf("cycle by patch = %v", err)
	}
	if p, _ := m.Get("demo"); !reflect.DeepEqual(p.Tasks[2].DependsOn, []string{"F0-01"}) {
		t.Errorf("a rejected patch must not be stored: %v", p.Tasks[2].DependsOn)
	}
}
