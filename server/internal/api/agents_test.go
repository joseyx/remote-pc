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
	claude := agenthook.Event{Agent: agenthook.AgentClaude, Event: "PermissionRequest", ConversationID: "abc123", Tool: "Bash"}
	if rec := postHookEvent(t, routes, "test-secret-token", claude); rec.Code != http.StatusNoContent {
		t.Fatalf("claude event: %d: %s", rec.Code, rec.Body.String())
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

func TestAgentStore_FollowsAClaudeTurn(t *testing.T) {
	st := newAgentStore(10)
	t0 := time.Now().Add(-time.Minute)
	i := 0
	send := func(ev agenthook.Event) AgentConversation {
		ev.Agent, ev.ConversationID, ev.At = agenthook.AgentClaude, "abc123", t0.Add(time.Duration(i)*time.Second)
		i++
		return st.apply(ev, "")
	}
	check := func(c AgentConversation, step, state, tool string) {
		t.Helper()
		if c.HookState != state || c.PendingTool != tool {
			t.Fatalf("%s: want %s/%q, got %+v", step, state, tool, c)
		}
	}

	c := send(agenthook.Event{Event: "SessionStart", Source: "startup"})
	check(c, "a new session waits at its prompt", agentstate.HookTurnEnded, "")
	if !c.SessionStarted {
		t.Fatalf("a new session is not a turn that ended: %+v", c)
	}
	c = send(agenthook.Event{Event: "UserPromptSubmit"})
	check(c, "the prompt starts a turn", agentstate.HookRunning, "")
	if c.SessionStarted {
		t.Fatalf("a running turn is no fresh session: %+v", c)
	}
	if !c.TurnStartedAt.Equal(t0.Add(time.Second)) {
		t.Fatalf("the turn starts with the prompt: %+v", c)
	}
	send(agenthook.Event{Event: "PreToolUse", Tool: "Read", ToolCallID: "toolu_read"})
	check(send(agenthook.Event{Event: "PreToolUse", Tool: "Bash", ToolCallID: "toolu_bash"}), "PreToolUse", agentstate.HookToolPending, "Bash")
	opened := send(agenthook.Event{Event: "PermissionRequest", Tool: "Bash"})
	check(opened, "the dialog opens", agentstate.HookPrompt, "Bash")
	if !opened.PromptAt.Equal(opened.UpdatedAt) {
		t.Fatalf("the prompt opens at its event: %+v", opened)
	}
	c = send(agenthook.Event{Event: "Notification", NotificationType: "permission_prompt"})
	check(c, "the reminder of an open prompt", agentstate.HookPrompt, "Bash")
	if !c.PromptAt.Equal(opened.PromptAt) {
		t.Fatalf("the reminder of an open prompt must not move its time: %+v", c)
	}
	c = send(agenthook.Event{Event: "PostToolUse", Tool: "Read", ToolCallID: "toolu_read"})
	check(c, "a parallel tool finishing", agentstate.HookPrompt, "Bash")
	if !c.PromptAt.Equal(opened.PromptAt) {
		t.Fatalf("a parallel tool finishing must not move the prompt's time: %+v", c)
	}
	c = send(agenthook.Event{Event: "PostToolUse", Tool: "Bash", ToolCallID: "toolu_bash"})
	check(c, "the prompted tool finishing", agentstate.HookRunning, "")
	if !c.PromptAt.IsZero() {
		t.Fatalf("a closed prompt keeps no time: %+v", c)
	}
	check(send(agenthook.Event{Event: "SessionStart", Source: "compact"}), "a compaction mid-turn", agentstate.HookRunning, "")

	c = send(agenthook.Event{Event: "PostToolUseFailure", Tool: "Bash", Error: "exit 1"})
	if c.HookState != agentstate.HookRunning || c.LastError != "exit 1" {
		t.Fatalf("a failed tool keeps the turn going: %+v", c)
	}
	send(agenthook.Event{Event: "PreToolUse", Tool: "Edit", ToolCallID: "toolu_edit"})
	check(send(agenthook.Event{Event: "Notification", NotificationType: "permission_prompt"}), "the late permission notification", agentstate.HookPrompt, "Edit")
	check(send(agenthook.Event{Event: "PostToolUse", Tool: "Edit", ToolCallID: "toolu_edit"}), "Edit ran", agentstate.HookRunning, "")
	check(send(agenthook.Event{Event: "Notification", NotificationType: "auth_success"}), "another notification", agentstate.HookRunning, "")
	check(send(agenthook.Event{Event: "Notification", NotificationType: "elicitation_dialog"}), "an MCP question", agentstate.HookPrompt, "")

	c = send(agenthook.Event{Event: "StopFailure"})
	if c.HookState != agentstate.HookTurnEnded || c.LastError == "" || c.SessionStarted {
		t.Fatalf("a turn ended by an API error must carry an error: %+v", c)
	}
	send(agenthook.Event{Event: "UserPromptSubmit"})
	c = send(agenthook.Event{Event: "Interrupt", TerminationReason: "permission_denied"})
	if c.HookState != agentstate.HookTurnEnded || c.TerminationReason != "permission_denied" || c.LastError != "" {
		t.Fatalf("an interrupted turn ends without an error: %+v", c)
	}
	c = send(agenthook.Event{Event: "SessionStart", Source: "clear"})
	if c.HookState != agentstate.HookTurnEnded || c.TerminationReason != "" || !c.SessionStarted || !c.TurnStartedAt.IsZero() {
		t.Fatalf("/clear leaves a fresh prompt, with no turn: %+v", c)
	}
	send(agenthook.Event{Event: "UserPromptSubmit"})
	c = send(agenthook.Event{Event: "Stop"})
	if c.HookState != agentstate.HookTurnEnded || c.SessionStarted {
		t.Fatalf("a turn after /clear ends like any other: %+v", c)
	}
}

// Parallel calls of the same tool: Claude Code's PermissionRequest carries no call ID, so the prompt
// stays open until every call that was running has finished.
func TestAgentStore_KeepsAPromptWhileAParallelCallRuns(t *testing.T) {
	st := newAgentStore(10)
	t0 := time.Now().Add(-time.Minute)
	i := 0
	send := func(ev agenthook.Event) AgentConversation {
		ev.Agent, ev.ConversationID, ev.At = agenthook.AgentClaude, "abc123", t0.Add(time.Duration(i)*time.Second)
		i++
		return st.apply(ev, "")
	}
	send(agenthook.Event{Event: "UserPromptSubmit"})
	send(agenthook.Event{Event: "PreToolUse", Tool: "Bash", ToolCallID: "toolu_1"})
	send(agenthook.Event{Event: "PreToolUse", Tool: "Bash", ToolCallID: "toolu_2"})
	send(agenthook.Event{Event: "PermissionRequest", Tool: "Bash"})
	if c := send(agenthook.Event{Event: "PostToolUse", Tool: "Bash", ToolCallID: "toolu_1"}); c.HookState != agentstate.HookPrompt {
		t.Fatalf("the other Bash call finishing must not answer the prompt: %+v", c)
	}
	if c := send(agenthook.Event{Event: "PostToolUseFailure", Tool: "Bash"}); c.HookState != agentstate.HookPrompt {
		t.Fatalf("a call that ended without an ID cannot be told apart, so the prompt stays: %+v", c)
	}
	if c := send(agenthook.Event{Event: "PostToolUse", Tool: "Bash", ToolCallID: "toolu_2"}); c.HookState != agentstate.HookRunning {
		t.Fatalf("with every call finished, the prompt was answered: %+v", c)
	}

	// A denied call never reports its end; the next turn starts with no call open.
	send(agenthook.Event{Event: "PreToolUse", Tool: "Bash", ToolCallID: "toolu_denied"})
	send(agenthook.Event{Event: "Stop"})
	send(agenthook.Event{Event: "UserPromptSubmit"})
	send(agenthook.Event{Event: "PreToolUse", Tool: "Edit", ToolCallID: "toolu_3"})
	send(agenthook.Event{Event: "PermissionRequest", Tool: "Edit"})
	if c := send(agenthook.Event{Event: "PostToolUse", Tool: "Edit", ToolCallID: "toolu_3"}); c.HookState != agentstate.HookRunning {
		t.Fatalf("a call left open by an earlier turn must not hold the prompt: %+v", c)
	}
}

// A call Orbit could not record (no ID, or past maxOpenCalls) may be the one waiting on the prompt,
// so the prompt stays open until the turn moves on.
func TestAgentStore_KeepsAPromptWhileACallIsUntracked(t *testing.T) {
	for name, starts := range map[string]func(send func(agenthook.Event) AgentConversation){
		"a call that started without an ID": func(send func(agenthook.Event) AgentConversation) {
			send(agenthook.Event{Event: "PreToolUse", Tool: "Bash"})
			send(agenthook.Event{Event: "PreToolUse", Tool: "Bash", ToolCallID: "toolu_last"})
		},
		"a call past the limit": func(send func(agenthook.Event) AgentConversation) {
			for n := 0; n < maxOpenCalls; n++ {
				send(agenthook.Event{Event: "PreToolUse", Tool: "Read", ToolCallID: fmt.Sprintf("toolu_%d", n)})
			}
			send(agenthook.Event{Event: "PreToolUse", Tool: "Bash", ToolCallID: "toolu_over"})
			for n := 1; n < maxOpenCalls; n++ {
				send(agenthook.Event{Event: "PostToolUse", Tool: "Read", ToolCallID: fmt.Sprintf("toolu_%d", n)})
			}
			// toolu_0 is still open; it is the last recorded call to finish below.
		},
	} {
		t.Run(name, func(t *testing.T) {
			st := newAgentStore(10)
			t0 := time.Now().Add(-time.Hour)
			i := 0
			send := func(ev agenthook.Event) AgentConversation {
				ev.Agent, ev.ConversationID, ev.At = agenthook.AgentClaude, "abc123", t0.Add(time.Duration(i)*time.Second)
				i++
				return st.apply(ev, "")
			}
			send(agenthook.Event{Event: "UserPromptSubmit"})
			starts(send)
			send(agenthook.Event{Event: "PermissionRequest", Tool: "Bash"})
			last := "toolu_last"
			if name == "a call past the limit" {
				last = "toolu_0"
			}
			if c := send(agenthook.Event{Event: "PostToolUse", Tool: "Bash", ToolCallID: last}); c.HookState != agentstate.HookPrompt {
				t.Fatalf("the last recorded call finishing must not answer the prompt: %+v", c)
			}
			// The next turn starts with every call tracked again.
			send(agenthook.Event{Event: "Stop"})
			send(agenthook.Event{Event: "UserPromptSubmit"})
			send(agenthook.Event{Event: "PreToolUse", Tool: "Bash", ToolCallID: "toolu_next"})
			send(agenthook.Event{Event: "PermissionRequest", Tool: "Bash"})
			if c := send(agenthook.Event{Event: "PostToolUse", Tool: "Bash", ToolCallID: "toolu_next"}); c.HookState != agentstate.HookRunning {
				t.Fatalf("a new turn must track its calls again: %+v", c)
			}
		})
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
