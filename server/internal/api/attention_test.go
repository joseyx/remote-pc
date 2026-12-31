package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"orbit/internal/agenthook"
	"orbit/internal/agentstate"
	"orbit/internal/attention"
	"orbit/internal/bubble"
	"orbit/internal/clickup"
	"orbit/internal/session"
	"orbit/internal/vtscreen"
)

// capturedScreen renders the first upto bytes of a real agent's output, captured through ConPTY
// (see vtscreen/testdata), as its terminal's screen shows it.
func capturedScreen(t *testing.T, fixture string, cols, rows, upto int) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "vtscreen", "testdata", fixture))
	if err != nil {
		t.Fatal(err)
	}
	if upto > 0 {
		data = data[:upto]
	}
	s := vtscreen.New(cols, rows)
	s.Write(data)
	return s.Lines()
}

// The inbox as the daemon builds it: agent states from real hook events, dialogs from real
// screens, and ClickUp mentions.
func TestBuildAttention(t *testing.T) {
	s := &Server{agents: newAgentStore(10), reports: newAgentReportStore(10), agentTracker: agentstate.NewTracker()}
	now := time.Now()
	created := now.Add(-time.Hour)
	silent := now.Add(-time.Minute)
	writing := now.Add(-time.Second)

	agy := agentTerm("agy-1", "brif-main", "agy", `C:\w\brif`, created)
	agy.Name, agy.LastOutputAt = "Antigravity", &silent
	claude := agentTerm("claude-1", "tar-1", "claude", `C:\w\tar-1`, created)
	claude.Name, claude.LastOutputAt = "Claude", &silent
	busy := agentTerm("claude-2", "tar-2", "claude", `C:\w\tar-2`, created)
	busy.LastOutputAt = &writing
	done := agentTerm("claude-3", "tar-3", "claude", `C:\w\tar-3`, created)
	done.LastOutputAt = &silent
	shell := agentTerm("shell-1", "brif-main", "shell", `C:\w\brif`, created)
	infos := []*session.SessionInfo{agy, claude, busy, done, shell}

	// agy waits on its permission prompt: a tool call over a silent terminal.
	s.agents.apply(agenthook.Event{Agent: "agy", Event: "PreInvocation", ConversationID: "c1", SessionID: "agy-1", At: now.Add(-3 * time.Minute)}, "brif-main")
	s.agents.apply(agenthook.Event{Agent: "agy", Event: "PreToolUse", ConversationID: "c1", SessionID: "agy-1", Tool: "run_command", At: now.Add(-2 * time.Minute)}, "brif-main")
	// Claude Code reported its prompt, later than agy's.
	s.agents.apply(agenthook.Event{Agent: "claude", Event: "UserPromptSubmit", ConversationID: "c2", SessionID: "claude-1", At: now.Add(-2 * time.Minute)}, "tar-1")
	s.agents.apply(agenthook.Event{Agent: "claude", Event: "PermissionRequest", ConversationID: "c2", SessionID: "claude-1", Tool: "Bash", At: now.Add(-90 * time.Second)}, "tar-1")
	// One works, one ended its turn.
	s.agents.apply(agenthook.Event{Agent: "claude", Event: "PreToolUse", ConversationID: "c3", SessionID: "claude-2", Tool: "Edit", At: now.Add(-5 * time.Second)}, "tar-2")
	s.agents.apply(agenthook.Event{Agent: "claude", Event: "UserPromptSubmit", ConversationID: "c4", SessionID: "claude-3", At: now.Add(-10 * time.Minute)}, "tar-3")
	s.agents.apply(agenthook.Event{Agent: "claude", Event: "Stop", ConversationID: "c4", SessionID: "claude-3", At: now.Add(-5 * time.Minute)}, "tar-3")
	s.fillAgentStates(infos, now, true)

	screens := map[string][]string{
		"agy-1":    capturedScreen(t, "agy-permission.bin", 120, 32, 0),
		"claude-1": capturedScreen(t, "claude-prompts.bin", 120, 34, 4273),
		"claude-3": capturedScreen(t, "claude-prompts.bin", 120, 34, 14171),
	}
	read := map[string]bool{}
	screenOf := func(id string) []string {
		read[id] = true
		return screens[id]
	}
	bubbles := map[string]*bubble.Bubble{
		"brif-main": {ID: "brif-main", Name: "Brif", Workspace: "brif"},
		"tar-1":     {ID: "tar-1", Name: "TAR-1", Workspace: "aditum"},
	}
	bubbleOf := func(id string) (*bubble.Bubble, bool) { b, ok := bubbles[id]; return b, ok }
	answeredAt := now
	mentions := []clickup.Mention{
		{CommentID: "90", TaskName: "Revisar scraper", Author: "Ana", Text: "@yo ¿lo ves?", Date: now.Add(-time.Hour)},
		{CommentID: "91", TaskName: "Viejo", Date: now.Add(-2 * time.Hour), DoneAt: &answeredAt},
	}

	items := buildAttention(infos, screenOf, bubbleOf, mentions)
	var order []string
	for _, it := range items {
		order = append(order, it.Kind+":"+it.SessionID)
	}
	want := []string{"permission:agy-1", "permission:claude-1", "finished:claude-3", "mention:"}
	if len(order) != len(want) {
		t.Fatalf("inbox = %q, want %q", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("inbox = %q, want %q", order, want)
		}
	}

	agyItem := items[0]
	if agyItem.BubbleName != "Brif" || agyItem.Workspace != "brif" || agyItem.Agent != "agy" || agyItem.Tool != "run_command" {
		t.Errorf("agy item = %+v", agyItem)
	}
	if agyItem.Prompt == nil || len(agyItem.Prompt.Options) != 4 || agyItem.Prompt.Options[3].Label != "No, cancel" {
		t.Errorf("agy item prompt = %+v, want its four options", agyItem.Prompt)
	}
	if p := items[1].Prompt; p == nil || p.Text[len(p.Text)-1] != "Do you want to proceed?" || !p.Options[0].Selected {
		t.Errorf("claude item prompt = %+v", p)
	}
	if fin := items[2]; fin.Prompt != nil || len(fin.Tail) == 0 {
		t.Errorf("finished item = %+v, want the end of its screen and no dialog", fin)
	}
	if m := items[3]; m.ID != "clickup:90" || m.Summary != "Revisar scraper" || m.Mention == nil {
		t.Errorf("mention item = %+v", m)
	}
	if read["claude-2"] || read["shell-1"] {
		t.Errorf("screens read for terminals outside the inbox: %v", read)
	}
}

func TestHandleAttention(t *testing.T) {
	srv, cleanup := setupTestServer(t)
	defer cleanup()
	routes := srv.Routes()

	req := httptest.NewRequest(http.MethodGet, "/api/attention", nil)
	w := httptest.NewRecorder()
	routes.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("without the token: %d, want 401", w.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/attention", nil)
	req.Header.Set("Authorization", "Bearer test-secret-token")
	w = httptest.NewRecorder()
	routes.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/attention = %d: %s", w.Code, w.Body.String())
	}
	var body struct {
		Items []attention.Item `json:"items"`
		Count int              `json:"count"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Items == nil || body.Count != 0 {
		t.Errorf("an Orbit with no terminals: %s, want an empty list", w.Body.String())
	}
}
