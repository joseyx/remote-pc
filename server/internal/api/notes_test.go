package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func noteField(t *testing.T, out map[string]any, key string) string {
	t.Helper()
	n, ok := out["note"].(map[string]any)
	if !ok {
		t.Fatalf("response without note: %v", out)
	}
	s, _ := n[key].(string)
	return s
}

func TestNotesAPI(t *testing.T) {
	srv, h, _ := setupProjectsServer(t)

	code, out := projectsCall(t, h, "POST", "/api/notes", `{"title":"Ahorro de cuota","body":"- Una conversación por tarea","tags":["Agentes","cuota"]}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, out)
	}
	id, hash := noteField(t, out, "id"), noteField(t, out, "hash")
	if id != "ahorro-de-cuota" || hash == "" {
		t.Fatalf("id = %q, hash = %q", id, hash)
	}
	if !strings.HasPrefix(noteField(t, out, "path"), srv.notesMgr.Dir()) {
		t.Errorf("path = %q", noteField(t, out, "path"))
	}

	if code, out = projectsCall(t, h, "POST", "/api/notes", `{"title":"  "}`); code != http.StatusBadRequest {
		t.Errorf("empty title = %d %v", code, out)
	}

	code, out = projectsCall(t, h, "GET", "/api/notes?q=conversacion&tag=cuota", "")
	list, _ := out["notes"].([]any)
	tags, _ := out["tags"].([]any)
	if code != http.StatusOK || len(list) != 1 || len(tags) != 2 {
		t.Fatalf("list = %d %v", code, out)
	}
	if code, out = projectsCall(t, h, "GET", "/api/notes?title="+url.QueryEscape("AHORRO de cuota"), ""); code != http.StatusOK || len(out["notes"].([]any)) != 1 {
		t.Errorf("find by title = %d %v", code, out)
	}

	code, out = projectsCall(t, h, "POST", "/api/notes/"+id+"/append", `{"text":"- Responder rápido mantiene la caché","tags":["cache"]}`)
	if code != http.StatusOK || !strings.Contains(noteField(t, out, "body"), "mantiene la caché") {
		t.Fatalf("append = %d %v", code, out)
	}
	afterAppend := noteField(t, out, "hash")

	// The editor still holds the hash from before the append: 409 with the current note.
	code, out = projectsCall(t, h, "PUT", "/api/notes/"+id, `{"body":"pisado","baseHash":"`+hash+`"}`)
	if code != http.StatusConflict || noteField(t, out, "hash") != afterAppend {
		t.Fatalf("stale update = %d %v", code, out)
	}
	code, out = projectsCall(t, h, "PUT", "/api/notes/"+id, `{"title":"Ahorro de cuota (Pro)","baseHash":"`+afterAppend+`"}`)
	if code != http.StatusOK || noteField(t, out, "title") != "Ahorro de cuota (Pro)" || noteField(t, out, "id") != id {
		t.Fatalf("update = %d %v", code, out)
	}
	if code, _ = projectsCall(t, h, "PUT", "/api/notes/"+id, `{}`); code != http.StatusBadRequest {
		t.Errorf("empty update = %d", code)
	}

	for _, bad := range []string{"no-existe", "..%2Fsecreto"} {
		if code, _ = projectsCall(t, h, "GET", "/api/notes/"+bad, ""); code != http.StatusNotFound {
			t.Errorf("GET %s = %d", bad, code)
		}
	}

	if code, _ = projectsCall(t, h, "DELETE", "/api/notes/"+id, ""); code != http.StatusOK {
		t.Fatalf("delete = %d", code)
	}
	if code, _ = projectsCall(t, h, "GET", "/api/notes/"+id, ""); code != http.StatusNotFound {
		t.Errorf("deleted note = %d", code)
	}
}

func TestNotesChangesPublishAHint(t *testing.T) {
	srv, h, _ := setupProjectsServer(t)
	ch := srv.events.subscribe()
	defer srv.events.unsubscribe(ch)
	if code, out := projectsCall(t, h, "POST", "/api/notes", `{"title":"Hint"}`); code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, out)
	}
	if joined := strings.Join(drain(ch, 500*time.Millisecond), ","); !strings.Contains(joined, `{"type":"notes"}`) {
		t.Fatalf("creating a note should publish a notes hint, got %q", joined)
	}
}
