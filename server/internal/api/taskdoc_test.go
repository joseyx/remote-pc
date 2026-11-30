package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"orbit/internal/calendar"
)

// taskDocBubble returns the id and folder of the demo workspace's root bubble.
func taskDocBubble(t *testing.T, srv *Server) (string, string) {
	t.Helper()
	for _, b := range srv.bubbleMgr.SnapshotBubbles() {
		if b.Workspace == "demo" {
			return b.ID, b.Path
		}
	}
	t.Fatal("the demo workspace has no bubble")
	return "", ""
}

func taskDocField(t *testing.T, out map[string]any, field string) any {
	t.Helper()
	doc, ok := out["doc"].(map[string]any)
	if !ok {
		t.Fatalf("response without doc: %v", out)
	}
	return doc[field]
}

func TestTaskDocAPI(t *testing.T) {
	srv, h, _ := setupProjectsServer(t)
	id, dir := taskDocBubble(t, srv)
	base := "/api/bubbles/" + id + "/task"
	hints := srv.events.subscribe()
	defer srv.events.unsubscribe(hints)

	if code, _ := projectsCall(t, h, "GET", "/api/bubbles/nope/task", ""); code != http.StatusNotFound {
		t.Errorf("unknown bubble = %d", code)
	}

	// No TASK.md yet.
	code, out := projectsCall(t, h, "GET", base, "")
	if code != http.StatusOK || taskDocField(t, out, "exists") != false || out["lastHandoff"] != nil {
		t.Fatalf("empty GET = %d %v", code, out)
	}
	emptyHash := taskDocField(t, out, "hash").(string)

	// The Cockpit (or an agent) sets the description: the file is created with the bubble header.
	code, out = projectsCall(t, h, "PATCH", base+"/sections/description",
		`{"body":"Descripción traída del tracker","baseHash":"`+emptyHash+`"}`)
	if code != http.StatusOK {
		t.Fatalf("PATCH description = %d %v", code, out)
	}
	content := taskDocField(t, out, "content").(string)
	if !strings.HasPrefix(content, "# Tarea: ") || !strings.Contains(content, "## Descripción\n\nDescripción traída del tracker") {
		t.Errorf("content after PATCH:\n%s", content)
	}
	select {
	case msg := <-hints:
		if msg != `{"type":"taskdoc"}` {
			t.Errorf("hint = %s", msg)
		}
	case <-time.After(2 * time.Second):
		t.Error("saving TASK.md must publish a taskdoc hint")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "TASK.md")); err != nil || string(data) != content {
		t.Errorf("TASK.md on disk differs (err %v)", err)
	}
	exclude, _ := os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if !strings.Contains(string(exclude), "TASK.md") {
		t.Error("TASK.md must be excluded from Git")
	}

	// A stale version is rejected with the current doc.
	if code, out := projectsCall(t, h, "PUT", base, `{"content":"pisado","baseHash":"`+emptyHash+`"}`); code != http.StatusConflict ||
		!strings.Contains(taskDocField(t, out, "content").(string), "Descripción traída") {
		t.Fatalf("stale PUT = %d %v", code, out)
	}

	// Criteria from a list, then notes appended, then a checkbox toggled.
	code, out = projectsCall(t, h, "PATCH", base+"/sections/criteria", `{"items":["Primer criterio","Segundo criterio"]}`)
	if code != http.StatusOK || taskDocField(t, out, "checkboxes") != float64(2) {
		t.Fatalf("PATCH criteria = %d %v", code, out)
	}
	projectsCall(t, h, "PATCH", base+"/sections/notes", `{"body":"Nota 1"}`)
	code, out = projectsCall(t, h, "PATCH", base+"/sections/notes", `{"body":"Nota 2","append":true}`)
	if code != http.StatusOK || !strings.Contains(taskDocField(t, out, "content").(string), "## Notas de trabajo\n\nNota 1\n\nNota 2") {
		t.Fatalf("append notes = %d %v", code, out)
	}
	hash := taskDocField(t, out, "hash").(string)
	// The page sends the text it shows next to the box: another box's text is a conflict.
	if code, out := projectsCall(t, h, "POST", base+"/checkboxes/1", `{"checked":true,"text":"Primer criterio"}`); code != http.StatusConflict || out["doc"] == nil {
		t.Fatalf("mismatched text = %d %v", code, out)
	}
	code, out = projectsCall(t, h, "POST", base+"/checkboxes/1", `{"checked":true,"text":"Segundo criterio","baseHash":"`+hash+`"}`)
	if code != http.StatusOK || !strings.Contains(taskDocField(t, out, "content").(string), "- [ ] Primer criterio\n- [x] Segundo criterio") {
		t.Fatalf("toggle = %d %v", code, out)
	}
	// Re-importing the criteria keeps the checked one.
	_, out = projectsCall(t, h, "PATCH", base+"/sections/criteria", `{"items":["Segundo criterio","Tercero"]}`)
	if c := taskDocField(t, out, "content").(string); !strings.Contains(c, "- [x] Segundo criterio\n- [ ] Tercero") || strings.Contains(c, "Primer criterio") {
		t.Errorf("re-imported criteria:\n%s", c)
	}

	// Bad requests.
	for _, tc := range []struct{ method, path, body string }{
		{"PATCH", base + "/sections/otra", `{"body":"x"}`},
		{"PATCH", base + "/sections/notes", `{"items":["x"]}`},
		{"PATCH", base + "/sections/notes", `{}`},
		{"POST", base + "/checkboxes/9", `{"checked":true}`},
		{"POST", base + "/checkboxes/-1", `{"checked":true}`},
		{"POST", base + "/checkboxes/0", `{}`},
		{"PUT", base, `{}`},
		{"PUT", base, `no es json`},
	} {
		if code, out := projectsCall(t, h, tc.method, tc.path, tc.body); code != http.StatusBadRequest {
			t.Errorf("%s %s %s = %d %v", tc.method, tc.path, tc.body, code, out)
		}
	}

	// Full replace, and the last handoff of the bubble comes with the doc.
	if code, out := projectsCall(t, h, "PUT", base, `{"content":"# Tarea: a mano\r\n\r\nTexto\r\n"}`); code != http.StatusOK ||
		taskDocField(t, out, "content") != "# Tarea: a mano\n\nTexto\n" {
		t.Fatalf("PUT = %d %v", code, out)
	}
	if _, err := srv.calendarMgr.AddHandoff(calendar.HandoffItem{BubbleID: id, Summary: "Hecho", Pending: "Falta X", Status: "in_progress"}, ""); err != nil {
		t.Fatal(err)
	}
	_, out = projectsCall(t, h, "GET", base, "")
	if last, _ := out["lastHandoff"].(map[string]any); last == nil || last["pending"] != "Falta X" {
		t.Errorf("lastHandoff = %v", out["lastHandoff"])
	}
}
