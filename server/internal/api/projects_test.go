package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"orbit/internal/bubble"
	"orbit/internal/config"
	"orbit/internal/session"
)

const projectsTestDef = `{
  "id": "demo",
  "workspace": "demo",
  "name": "Demo",
  "phases": [
    {"id": "F0", "name": "Fase 0", "branchPrefix": "hotfix", "baseBranch": "main"},
    {"id": "F1", "name": "Fase 1"}
  ],
  "tasks": [
    {"key": "EXT-1", "title": "Dependencia externa", "external": true, "status": "done"},
    {"key": "F0-01", "externalId": "PRJ-101", "title": "Primera", "phaseId": "F0", "status": "done"},
    {"key": "F0-02", "externalId": "PRJ-102", "title": "Segunda", "phaseId": "F0", "dependsOn": ["F0-01", "EXT-1"],
     "url": "https://tracker.example.com/PRJ-102", "summary": "Detalle de la segunda"},
    {"key": "F1-01", "externalId": "PRJ-201", "title": "Tercera", "phaseId": "F1", "dependsOn": ["PRJ-102"], "notes": "local"}
  ]
}`

// setupProjectsServer starts a server whose only workspace, "demo", is a temporary git repository
// (seeded in workspaces.json so no default workspace is registered).
func setupProjectsServer(t *testing.T) (*Server, http.Handler, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "orbit-projects-test-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", repo, "init", "-b", "main").Run(); err != nil {
		t.Skipf("git not available: %v", err)
	}
	_ = exec.Command("git", "-C", repo, "config", "user.email", "test@orbit.local").Run()
	_ = exec.Command("git", "-C", repo, "config", "user.name", "Orbit Tester").Run()
	_ = exec.Command("git", "-C", repo, "commit", "--allow-empty", "-m", "init").Run()

	ws, _ := json.Marshal([]bubble.WorkspaceInfo{{ID: "demo", Name: "Demo", Type: "demo", BasePath: repo, DefaultBase: "main"}})
	if err := os.WriteFile(filepath.Join(dir, "workspaces.json"), ws, 0644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Port: "8080", AuthToken: "test-secret-token", DataDir: dir}
	srv := NewServer(cfg, session.NewManager(1024, filepath.Join(dir, "sessions_state.json")), "1.0.0")
	return srv, srv.Routes(), dir
}

func projectsCall(t *testing.T, h http.Handler, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-secret-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func viewTask(t *testing.T, view map[string]any, key string) map[string]any {
	t.Helper()
	tasks, _ := view["tasks"].([]any)
	for _, raw := range tasks {
		task := raw.(map[string]any)
		if task["key"] == key {
			return task
		}
	}
	t.Fatalf("task %s not in view: %v", key, view)
	return nil
}

func TestProjectsCRUDAndSync(t *testing.T) {
	srv, h, dir := setupProjectsServer(t)
	hints := srv.events.subscribe()
	defer srv.events.unsubscribe(hints)

	// Unauthenticated calls are rejected.
	req := httptest.NewRequest("GET", "/api/projects", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no token = %d", w.Code)
	}

	if code, out := projectsCall(t, h, "POST", "/api/projects", strings.Replace(projectsTestDef, `"workspace": "demo"`, `"workspace": "nope"`, 1)); code != http.StatusBadRequest {
		t.Fatalf("unknown workspace = %d %v", code, out)
	}
	if code, out := projectsCall(t, h, "POST", "/api/projects", `{"workspace":"demo","name":"X","tasks":[{"key":"A","title":"a"}]}`); code != http.StatusBadRequest {
		t.Fatalf("task without phase = %d %v", code, out)
	}
	code, view := projectsCall(t, h, "POST", "/api/projects", projectsTestDef)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, view)
	}
	select {
	case msg := <-hints:
		if msg != `{"type":"projects"}` {
			t.Errorf("hint = %s", msg)
		}
	case <-time.After(2 * time.Second):
		t.Error("creating a project must publish a projects hint")
	}
	if code, _ := projectsCall(t, h, "POST", "/api/projects", projectsTestDef); code != http.StatusConflict {
		t.Fatalf("duplicate create = %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "projects.json")); err != nil {
		t.Fatalf("projects.json not written: %v", err)
	}

	f2 := viewTask(t, view, "F0-02")
	if f2["ready"] != true || f2["plannedBranch"] != "hotfix/PRJ-102" || f2["plannedBase"] != "main" {
		t.Errorf("F0-02 = %v", f2)
	}
	if f1 := viewTask(t, view, "F1-01"); f1["ready"] != false || len(f1["blockedBy"].([]any)) != 1 || f1["plannedBranch"] != "PRJ-201" {
		t.Errorf("F1-01 = %v", f1)
	}

	code, list := projectsCall(t, h, "GET", "/api/projects?workspace=DEMO", "")
	if code != http.StatusOK || list["readyCount"] != float64(1) || len(list["projects"].([]any)) != 1 {
		t.Fatalf("list = %d %v", code, list)
	}
	if _, list = projectsCall(t, h, "GET", "/api/projects?workspace=otro", ""); len(list["projects"].([]any)) != 0 {
		t.Errorf("filtered list = %v", list)
	}

	// Inline edits: a wait holds the task, null clears it.
	code, view = projectsCall(t, h, "PATCH", "/api/projects/demo/tasks/prj-102", `{"wait":{"reason":"QA","until":"2999-01-01"},"notes":"n"}`)
	if f2 = viewTask(t, view, "F0-02"); code != http.StatusOK || f2["ready"] != false || f2["waiting"] != true {
		t.Fatalf("patch wait = %d %v", code, f2)
	}
	if code, out := projectsCall(t, h, "PATCH", "/api/projects/demo/tasks/F0-02", `{"status":"listo"}`); code != http.StatusBadRequest {
		t.Errorf("bad status = %d %v", code, out)
	}
	if code, _ := projectsCall(t, h, "PATCH", "/api/projects/demo/tasks/NOPE", `{"status":"done"}`); code != http.StatusNotFound {
		t.Errorf("unknown task = %d", code)
	}

	// Re-import keeps the wait and notes of F0-02 (the definition does not carry them).
	code, view = projectsCall(t, h, "PUT", "/api/projects/demo", projectsTestDef)
	if f2 = viewTask(t, view, "F0-02"); code != http.StatusOK || f2["waiting"] != true || f2["notes"] != "n" {
		t.Fatalf("replace = %d %v", code, f2)
	}
	if code, view = projectsCall(t, h, "PATCH", "/api/projects/demo/tasks/F0-02", `{"wait":null}`); viewTask(t, view, "F0-02")["wait"] != nil {
		t.Fatalf("clear wait = %d %v", code, view)
	}

	code, res := projectsCall(t, h, "POST", "/api/projects/demo/sync",
		`{"tasks":[{"externalId":"PRJ-102","status":"done","externalStatus":"Terminado"},{"key":"NOPE"},{"key":"F1-01","status":"??"}]}`)
	counts, _ := res["counts"].(map[string]any)
	if code != http.StatusOK || counts["updated"] != float64(1) || counts["not_found"] != float64(1) || counts["invalid"] != float64(1) || res["lastSyncAt"] == nil {
		t.Fatalf("sync = %d %v", code, res)
	}
	if ready, _ := res["readyTasks"].([]any); len(ready) != 1 || ready[0] != "F1-01" {
		t.Errorf("after sync F1-01 is ready: %v", res["readyTasks"])
	}

	if code, _ := projectsCall(t, h, "DELETE", "/api/projects/demo", ""); code != http.StatusOK {
		t.Fatalf("delete = %d", code)
	}
	if code, _ := projectsCall(t, h, "GET", "/api/projects/demo", ""); code != http.StatusNotFound {
		t.Fatalf("get deleted = %d", code)
	}
}

func TestProjectTaskBubble(t *testing.T) {
	srv, h, _ := setupProjectsServer(t)
	if code, out := projectsCall(t, h, "POST", "/api/projects", projectsTestDef); code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, out)
	}

	if code, _ := projectsCall(t, h, "POST", "/api/projects/demo/tasks/EXT-1/bubble", ""); code != http.StatusBadRequest {
		t.Errorf("external task = %d", code)
	}
	code, out := projectsCall(t, h, "POST", "/api/projects/demo/tasks/F0-02/bubble", `{"spawnSession":false}`)
	if code != http.StatusCreated {
		t.Fatalf("start = %d %v", code, out)
	}
	b, _ := out["bubble"].(map[string]any)
	if b["branch"] != "hotfix/PRJ-102" {
		t.Fatalf("bubble = %v", b)
	}
	t.Cleanup(func() { _ = srv.bubbleMgr.DeleteBubble(b["id"].(string)) })

	brief, err := os.ReadFile(filepath.Join(b["path"].(string), "TASK.md"))
	if err != nil || !strings.Contains(string(brief), "PRJ-102 · Segunda") || !strings.Contains(string(brief), "https://tracker.example.com/PRJ-102") {
		t.Errorf("TASK.md = %s (%v)", brief, err)
	}

	_, view := projectsCall(t, h, "GET", "/api/projects/demo", "")
	tb, _ := viewTask(t, view, "F0-02")["bubble"].(map[string]any)
	if tb == nil || tb["id"] != b["id"] {
		t.Errorf("the task must show its bubble: %v", viewTask(t, view, "F0-02"))
	}
	if code, out = projectsCall(t, h, "POST", "/api/projects/demo/tasks/F0-02/bubble", ""); code != http.StatusConflict {
		t.Errorf("second start = %d %v", code, out)
	}

	// The list carries the reverse map the sidebar uses: bubble -> project task. The repository
	// root (branch main) belongs to no task.
	_, list := projectsCall(t, h, "GET", "/api/projects", "")
	// F0-02 was the only ready task: with its bubble it has started, so the badge drops to 0.
	if list["readyCount"] != float64(0) {
		t.Errorf("readyCount with F0-02's bubble = %v", list["readyCount"])
	}
	links, _ := list["bubbleLinks"].([]any)
	if len(links) != 1 {
		t.Fatalf("bubbleLinks = %v", list["bubbleLinks"])
	}
	l := links[0].(map[string]any)
	if l["bubbleId"] != b["id"] || l["projectId"] != "demo" || l["taskKey"] != "F0-02" || l["externalId"] != "PRJ-102" ||
		l["phaseName"] != "Fase 0" || l["phaseOrder"] != float64(1) || l["status"] != "pending" || l["shortName"] != "Demo" {
		t.Errorf("link = %v", l)
	}
	if c, _ := l["color"].(string); len(c) != 7 || c[0] != '#' {
		t.Errorf("link color = %v", l["color"])
	}
	summaries, _ := list["projects"].([]any)
	if s := summaries[0].(map[string]any); s["color"] != l["color"] || s["shortName"] != "Demo" {
		t.Errorf("summary = %v", s)
	}
}
