package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"orbit/internal/agenthook"
	"orbit/internal/agentstate"
	"orbit/internal/attention"
	"orbit/internal/bubble"
	"orbit/internal/clickup"
	"orbit/internal/config"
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

// The inbox lists every pending mention, however many there are: the ones waiting longest come
// first, and they are the ones a limit on the store's newest-first list would drop.
func TestAttentionItems_ListsEveryPendingMention(t *testing.T) {
	dir, err := os.MkdirTemp("", "orbit-attention-test-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	const pending = clickupListLimit + 20
	now := time.Now().UTC()
	var ms []string
	for i := range pending + 1 { // m0 is the newest; the last one is answered
		at := now.Add(-time.Duration(i) * time.Hour).Format(time.RFC3339)
		ms = append(ms, fmt.Sprintf(`{"commentId":"m%d","taskId":"t1","taskName":"Tarea","author":"Ana","text":"revisa",`+
			`"date":%q,"detectedAt":%q,"reason":"mencion","answered":%t}`, i, at, at, i == pending))
	}
	seed := `{"version":1,"mentions":[` + strings.Join(ms, ",") + `]}`
	if err := os.WriteFile(filepath.Join(dir, clickupStoreFile), []byte(seed), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Port: "8080", AuthToken: "test-secret-token", DataDir: dir}
	srv := NewServer(cfg, session.NewManager(1024, filepath.Join(dir, "sessions_state.json")), "1.0.0")
	if err := srv.pluginMgr.Toggle(clickupPluginID, true); err != nil {
		t.Fatal(err)
	}

	items := srv.attentionItems()
	if len(items) != pending {
		t.Fatalf("the inbox has %d items, want the %d pending mentions", len(items), pending)
	}
	if first, last := items[0].ID, items[len(items)-1].ID; first != fmt.Sprintf("clickup:m%d", pending-1) || last != "clickup:m0" {
		t.Errorf("the inbox runs %s to %s, want the oldest pending mention first and the newest last", first, last)
	}
}

// Whether a dialog asks for permission or asks a question comes from the hook events, through the
// agent states, to the inbox. An MCP server's question names no tool, and must not be taken for a
// permission prompt; the permission prompt after it must not be taken for a question.
func TestAttention_DialogKindFollowsTheHooks(t *testing.T) {
	s := &Server{agents: newAgentStore(10), reports: newAgentReportStore(10), agentTracker: agentstate.NewTracker()}
	now := time.Now()
	drawn := now.Add(-time.Minute) // the terminal went silent before every prompt below
	claude := agentTerm("claude-1", "b1", "claude", `C:\w\b1`, now.Add(-time.Hour))
	claude.LastOutputAt = &drawn
	at := now.Add(-50 * time.Second)
	send := func(ev agenthook.Event) {
		ev.Agent, ev.ConversationID, ev.SessionID, ev.At = agenthook.AgentClaude, "c1", "claude-1", at
		at = at.Add(time.Second)
		s.agents.apply(ev, "b1")
	}
	expect := func(step, kind, dialog string) {
		t.Helper()
		infos := []*session.SessionInfo{claude}
		s.fillAgentStates(infos, now, true)
		items := buildAttention(infos, func(string) []string { return nil },
			func(string) (*bubble.Bubble, bool) { return nil, false }, nil)
		if len(items) != 1 || items[0].Kind != kind || claude.AgentDialog != dialog {
			t.Fatalf("%s: inbox %+v, dialog %q; want one %s item and dialog %q", step, items, claude.AgentDialog, kind, dialog)
		}
	}

	send(agenthook.Event{Event: "UserPromptSubmit"})
	send(agenthook.Event{Event: "PreToolUse", Tool: "Bash", ToolCallID: "t1"})
	send(agenthook.Event{Event: "PermissionRequest", Tool: "Bash"})
	expect("a permission prompt", attention.KindPermission, agentstate.DialogPermission)
	send(agenthook.Event{Event: "PostToolUse", Tool: "Bash", ToolCallID: "t1"})
	send(agenthook.Event{Event: "Notification", NotificationType: "elicitation_dialog"})
	expect("an MCP server's question", attention.KindQuestion, agentstate.DialogQuestion)
	send(agenthook.Event{Event: "PreToolUse", Tool: "Edit", ToolCallID: "t2"})
	send(agenthook.Event{Event: "Notification", NotificationType: "permission_prompt"})
	expect("a permission prompt known by its notification", attention.KindPermission, agentstate.DialogPermission)
	send(agenthook.Event{Event: "PostToolUse", Tool: "Edit", ToolCallID: "t2"})
	send(agenthook.Event{Event: "Notification", NotificationType: "elicitation_dialog"})
	send(agenthook.Event{Event: "PermissionRequest", Tool: "Bash"})
	expect("a permission prompt right after a question", attention.KindPermission, agentstate.DialogPermission)
	send(agenthook.Event{Event: "PreToolUse", Tool: "AskUserQuestion", ToolCallID: "t3"})
	send(agenthook.Event{Event: "PermissionRequest", Tool: "AskUserQuestion"})
	expect("Claude Code's question tool", attention.KindQuestion, agentstate.DialogQuestion)
}

// The user answers Claude Code's Bash prompt while the inbox reads the screen, and Claude Code
// opens its question: the screen shows the question, and the item must be the question's, not the
// Bash prompt's ID with the question's options. A terminal that keeps changing goes out without
// what its screen showed.
func TestReadAttention_PairsEachDialogWithTheStateItBelongsTo(t *testing.T) {
	s := &Server{agents: newAgentStore(10), reports: newAgentReportStore(10), agentTracker: agentstate.NewTracker()}
	now := time.Now()
	drawn := now.Add(-time.Minute)
	claude := agentTerm("claude-1", "b1", "claude", `C:\w\b1`, now.Add(-time.Hour))
	claude.LastOutputAt = &drawn
	at := now.Add(-50 * time.Second)
	send := func(ev agenthook.Event) time.Time {
		ev.Agent, ev.ConversationID, ev.SessionID, ev.At = agenthook.AgentClaude, "c1", "claude-1", at
		at = at.Add(time.Second)
		s.agents.apply(ev, "b1")
		return ev.At
	}
	listings := 0
	list := func() []*session.SessionInfo {
		listings++
		c := *claude
		infos := []*session.SessionInfo{&c}
		s.fillAgentStates(infos, now, true)
		return infos
	}
	permission := capturedScreen(t, "claude-prompts.bin", 120, 34, 4273) // the Bash prompt
	question := capturedScreen(t, "claude-prompts.bin", 120, 34, 0)      // the question after it
	none := func(string) (*bubble.Bubble, bool) { return nil, false }

	send(agenthook.Event{Event: "UserPromptSubmit"})
	send(agenthook.Event{Event: "PreToolUse", Tool: "Bash", ToolCallID: "t1"})
	bashAt := send(agenthook.Event{Event: "PermissionRequest", Tool: "Bash"})
	reads := 0
	screen := func(string) []string {
		reads++
		if reads == 1 { // answered and replaced between the listing and this read
			send(agenthook.Event{Event: "PostToolUse", Tool: "Bash", ToolCallID: "t1"})
			send(agenthook.Event{Event: "PreToolUse", Tool: "AskUserQuestion", ToolCallID: "t2"})
			askAt := send(agenthook.Event{Event: "PermissionRequest", Tool: "AskUserQuestion"})
			claude.LastOutputAt = &askAt // drawn as its hook ran
		}
		return question
	}
	items := readAttention(list, screen, none, nil)
	if len(items) != 1 || items[0].Kind != attention.KindQuestion || items[0].Prompt == nil ||
		items[0].ID == fmt.Sprintf("claude-1@%d", bashAt.UnixMilli()) || items[0].Prompt.Options[0].Label != "Tea" {
		t.Fatalf("inbox %+v, want the question's item with its own options", items)
	}

	// With the states stable, one read of each screen and two listings.
	listings, reads = 0, 0
	stable := func(string) []string { reads++; return question }
	if items := readAttention(list, stable, none, nil); len(items) != 1 || listings != 2 || reads != 1 {
		t.Errorf("a stable inbox took %d listings and %d screen reads, want 2 and 1", listings, reads)
	}

	// A terminal that changes on every read: its item goes out without its dialog.
	flip := 0
	restless := func(string) []string {
		flip++
		if flip%2 == 1 {
			send(agenthook.Event{Event: "PostToolUse", Tool: "AskUserQuestion", ToolCallID: "t2"})
			send(agenthook.Event{Event: "PreToolUse", Tool: "Bash", ToolCallID: "t2"})
			send(agenthook.Event{Event: "PermissionRequest", Tool: "Bash"})
			return permission
		}
		send(agenthook.Event{Event: "PostToolUse", Tool: "Bash", ToolCallID: "t2"})
		send(agenthook.Event{Event: "PreToolUse", Tool: "AskUserQuestion", ToolCallID: "t2"})
		send(agenthook.Event{Event: "PermissionRequest", Tool: "AskUserQuestion"})
		return question
	}
	items = readAttention(list, restless, none, nil)
	if len(items) != 1 || items[0].Prompt != nil || items[0].Tail != nil || flip != attentionReads {
		t.Errorf("a restless terminal: %d reads, inbox %+v; want %d reads and no dialog", flip, items, attentionReads)
	}

	// A terminal closed while its screen was read is gone from the inbox.
	closed := false
	gone := func() []*session.SessionInfo {
		if closed {
			return nil
		}
		return list()
	}
	items = readAttention(gone, func(string) []string { closed = true; return question }, none, nil)
	if len(items) != 0 {
		t.Errorf("a terminal closed during the read: inbox %+v, want it empty", items)
	}
}
