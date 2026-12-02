package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"orbit/internal/bubble"
)

func TestWorkspaceAllowedAgentsAPI(t *testing.T) {
	srv, h, _ := setupProjectsServer(t)

	// 1. Update demo workspace to allow only Antigravity (agy)
	code, _ := projectsCall(t, h, http.MethodPut, "/api/workspaces/demo", `{"allowedAgents":["agy"]}`)
	if code != http.StatusOK {
		t.Fatalf("PUT /api/workspaces/demo: got %d, want 200", code)
	}

	ws, ok := srv.bubbleMgr.LookupWorkspace("demo")
	if !ok {
		t.Fatalf("expected demo workspace")
	}
	if !ws.IsAgentAllowed(bubble.AgentAgy) || ws.IsAgentAllowed(bubble.AgentClaude) {
		t.Fatalf("expected agy-only workspace, got %#v", ws.AllowedAgents)
	}

	// 2. Reject invalid agent in PUT /api/workspaces/{id}
	code, _ = projectsCall(t, h, http.MethodPut, "/api/workspaces/demo", `{"allowedAgents":["invalid-agent"]}`)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid agent, got %d", code)
	}

	// Find root bubble for demo
	bubbles := srv.bubbleMgr.ListBubbles()
	if len(bubbles) == 0 {
		t.Fatalf("expected at least root bubble for demo")
	}
	rootBubble := bubbles[0]

	// 3. POST /api/sessions blocks claude by role on agy-only workspace
	req := httptest.NewRequest(http.MethodPost, "/api/sessions", strings.NewReader(
		`{"name":"Claude","cwd":`+mustJSON(t, rootBubble.Path)+`,"command":"claude","bubbleId":`+mustJSON(t, rootBubble.ID)+`,"role":"claude"}`,
	))
	req.Header.Set("Authorization", "Bearer test-secret-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when launching claude in agy-only workspace, got %d (%s)", w.Code, w.Body.String())
	}

	// 4. POST /api/sessions also blocks claude inferred from command even if role is shell
	req = httptest.NewRequest(http.MethodPost, "/api/sessions", strings.NewReader(
		`{"name":"Sneaky","cwd":`+mustJSON(t, rootBubble.Path)+`,"command":"claude.exe","bubbleId":`+mustJSON(t, rootBubble.ID)+`,"role":"shell"}`,
	))
	req.Header.Set("Authorization", "Bearer test-secret-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when command is claude.exe in agy-only workspace, got %d (%s)", w.Code, w.Body.String())
	}

	// 4b. POST /api/sessions blocks disallowed command even when role is an allowed agent
	req = httptest.NewRequest(http.MethodPost, "/api/sessions", strings.NewReader(
		`{"name":"SneakyRole","cwd":`+mustJSON(t, rootBubble.Path)+`,"command":"claude","bubbleId":`+mustJSON(t, rootBubble.ID)+`,"role":"agy"}`,
	))
	req.Header.Set("Authorization", "Bearer test-secret-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when role=agy and command=claude in agy-only workspace, got %d (%s)", w.Code, w.Body.String())
	}

	// 4c. Same mismatch protection in claude-only workspace (role=claude, command=agy -> 403)
	code, _ = projectsCall(t, h, http.MethodPut, "/api/workspaces/demo", `{"allowedAgents":["claude"]}`)
	if code != http.StatusOK {
		t.Fatalf("PUT claude-only: got %d", code)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/sessions", strings.NewReader(
		`{"name":"SneakyAgy","cwd":`+mustJSON(t, rootBubble.Path)+`,"command":"agy","bubbleId":`+mustJSON(t, rootBubble.ID)+`,"role":"claude"}`,
	))
	req.Header.Set("Authorization", "Bearer test-secret-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when role=claude and command=agy in claude-only workspace, got %d (%s)", w.Code, w.Body.String())
	}
	// Restore agy-only for the remaining assertions
	code, _ = projectsCall(t, h, http.MethodPut, "/api/workspaces/demo", `{"allowedAgents":["agy"]}`)
	if code != http.StatusOK {
		t.Fatalf("PUT restore agy-only: got %d", code)
	}

	// 5. POST /api/bubbles blocks disallowed sessionRole BEFORE creating the bubble
	beforeCount := len(srv.bubbleMgr.ListBubbles())
	req = httptest.NewRequest(http.MethodPost, "/api/bubbles", strings.NewReader(
		`{"workspace":"demo","taskId":"blocked-task","isWorktree":true,"spawnSession":true,"sessionRole":"claude"}`,
	))
	req.Header.Set("Authorization", "Bearer test-secret-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed bubble sessionRole, got %d (%s)", w.Code, w.Body.String())
	}
	if afterCount := len(srv.bubbleMgr.ListBubbles()); afterCount != beforeCount {
		t.Fatalf("bubble should not have been created on 403 (before=%d, after=%d)", beforeCount, afterCount)
	}

	// 6. POST /api/projects/{id}/tasks/{key}/bubble blocks disallowed sessionRole
	code, _ = projectsCall(t, h, http.MethodPost, "/api/projects", projectsTestDef)
	if code != http.StatusCreated {
		t.Fatalf("create project: got %d", code)
	}
	code, resp := projectsCall(t, h, http.MethodPost, "/api/projects/demo/tasks/F0-02/bubble", `{"spawnSession":true,"sessionRole":"claude"}`)
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed project task sessionRole, got %d (%v)", code, resp)
	}

	// 7. Handoff draft defaults to workspace's allowed agent ("agy")
	code, draft := projectsCall(t, h, http.MethodGet, "/api/calendar/handoff/draft?bubbleId="+rootBubble.ID, "")
	if code != http.StatusOK {
		t.Fatalf("GET handoff draft: got %d", code)
	}
	if draft["agent"] != bubble.AgentAgy {
		t.Fatalf("expected handoff draft agent to default to %q, got %v", bubble.AgentAgy, draft["agent"])
	}

	// 8. Shell-only workspace defaults handoff agent to "developer" and blocks "agent" auto role
	code, _ = projectsCall(t, h, http.MethodPut, "/api/workspaces/demo", `{"allowedAgents":[]}`)
	if code != http.StatusOK {
		t.Fatalf("PUT empty allowedAgents: got %d", code)
	}
	code, draft = projectsCall(t, h, http.MethodGet, "/api/calendar/handoff/draft?bubbleId="+rootBubble.ID, "")
	if code != http.StatusOK || draft["agent"] != "developer" {
		t.Fatalf("expected developer agent for shell-only workspace, got code=%d agent=%v", code, draft["agent"])
	}
	code, _ = projectsCall(t, h, http.MethodPost, "/api/projects/demo/tasks/F0-02/bubble", `{"spawnSession":true,"sessionRole":"agent"}`)
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 for sessionRole=agent on shell-only workspace, got %d", code)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
