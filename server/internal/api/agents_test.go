package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"orbit/internal/agenthook"
	"orbit/internal/agentstate"
)

func postHookEvent(t *testing.T, routes http.Handler, token string, ev any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("could not encode the test event: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/agents/hook-events", bytes.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	routes.ServeHTTP(rec, req)
	return rec
}

func listAgents(t *testing.T, routes http.Handler) []AgentConversation {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/agents", nil)
	req.Header.Set("Authorization", "Bearer test-secret-token")
	rec := httptest.NewRecorder()
	routes.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/agents = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Conversations []AgentConversation `json:"conversations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Conversations
}

func TestAgentHookEvents_RequireAuthAndValidPayload(t *testing.T) {
	srv, cleanup := setupTestServer(t)
	defer cleanup()
	routes := srv.Routes()
	ev := agenthook.Event{Agent: "agy", Event: "SessionStart", ConversationID: "c1"}

	if rec := postHookEvent(t, routes, "", ev); rec.Code != http.StatusUnauthorized {
		t.Fatalf("without a token: %d, want 401", rec.Code)
	}
	for name, bad := range map[string]agenthook.Event{
		"unknown agent":   {Agent: "other", Event: "Stop", ConversationID: "c1"},
		"no event":        {Agent: "agy", ConversationID: "c1"},
		"no conversation": {Agent: "agy", Event: "Stop"},
	} {
		if rec := postHookEvent(t, routes, "test-secret-token", bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d, want 400", name, rec.Code)
		}
	}
	if rec := postHookEvent(t, routes, "test-secret-token", ev); rec.Code != http.StatusNoContent {
		t.Fatalf("valid event: %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAgentHookEvents_FollowATurn(t *testing.T) {
	srv, cleanup := setupTestServer(t)
	defer cleanup()
	routes := srv.Routes()
	t0 := time.Now().Add(-time.Minute)
	send := func(i int, ev agenthook.Event) {
		ev.Agent, ev.ConversationID, ev.At = "agy", "conv-1", t0.Add(time.Duration(i)*time.Second)
		if rec := postHookEvent(t, routes, "test-secret-token", ev); rec.Code != http.StatusNoContent {
			t.Fatalf("event %s: %d: %s", ev.Event, rec.Code, rec.Body.String())
		}
	}
	state := func() AgentConversation {
		convs := listAgents(t, routes)
		if len(convs) != 1 {
			t.Fatalf("want one conversation, got %d", len(convs))
		}
		return convs[0]
	}

	send(0, agenthook.Event{Event: "SessionStart", Cwd: `C:\work\brif`})
	if c := state(); c.HookState != agentstate.HookRunning || c.Cwd != `C:\work\brif` {
		t.Fatalf("after SessionStart: %+v", c)
	}
	send(1, agenthook.Event{Event: "PreToolUse", Tool: "run_command"})
	if c := state(); c.HookState != agentstate.HookToolPending || c.PendingTool != "run_command" {
		t.Fatalf("after PreToolUse: %+v", c)
	}
	send(2, agenthook.Event{Event: "PostToolUse", Tool: "run_command"})
	if c := state(); c.HookState != agentstate.HookRunning || c.PendingTool != "" {
		t.Fatalf("after PostToolUse: %+v", c)
	}
	idle := true
	send(3, agenthook.Event{Event: "Stop", TerminationReason: "NO_TOOL_CALL", FullyIdle: &idle})
	c := state()
	if c.HookState != agentstate.HookTurnEnded || c.TerminationReason != "NO_TOOL_CALL" || c.FullyIdle == nil || !*c.FullyIdle {
		t.Fatalf("after Stop: %+v", c)
	}
	if c.Cwd != `C:\work\brif` || !c.StartedAt.Equal(t0) {
		t.Fatalf("cwd and start time must be kept: %+v", c)
	}
	if !c.TurnStartedAt.Equal(t0) {
		t.Fatalf("the turn started with SessionStart; tool events must not move it: %+v", c)
	}

	// A late, older event must not roll the state back.
	send(-1, agenthook.Event{Event: "PreToolUse", Tool: "late"})
	if c := state(); c.HookState != agentstate.HookTurnEnded {
		t.Fatalf("an older event changed the state: %+v", c)
	}
	// The next turn starts with PreInvocation.
	send(4, agenthook.Event{Event: "PreInvocation", SessionID: "sess-1"})
	if c := state(); c.HookState != agentstate.HookRunning || c.TerminationReason != "" {
		t.Fatalf("after PreInvocation: %+v", c)
	}
	// It starts a new turn, and later model calls of the same turn do not.
	send(5, agenthook.Event{Event: "PreInvocation"})
	if c := state(); !c.TurnStartedAt.Equal(t0.Add(4*time.Second)) || c.SessionID != "sess-1" {
		t.Fatalf("want the turn started at the first PreInvocation and the terminal kept: %+v", c)
	}
}

func TestAgentStore_EvictsOldestConversations(t *testing.T) {
	st := newAgentStore(3)
	base := time.Now()
	for i := 0; i < 5; i++ {
		st.apply(agenthook.Event{Agent: "agy", Event: "SessionStart", ConversationID: fmt.Sprintf("c%d", i), At: base.Add(time.Duration(i) * time.Second)}, "")
	}
	convs := st.list()
	if len(convs) != 3 || convs[0].ConversationID != "c4" || convs[2].ConversationID != "c2" {
		t.Fatalf("want c4, c3, c2 newest first, got %+v", convs)
	}
}
