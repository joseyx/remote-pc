package api

import (
	"testing"
	"time"

	"orbit/internal/agenthook"
	"orbit/internal/agentstate"
	"orbit/internal/session"
)

func agentTerm(id, bubbleID, role, cwd string, created time.Time) *session.SessionInfo {
	return &session.SessionInfo{ID: id, BubbleID: bubbleID, Role: role, Cwd: cwd, IsRunning: true, CreatedAt: created}
}

func TestConversationsBySession(t *testing.T) {
	base := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	conv := func(id, sessionID, bubbleID, cwd string, at time.Time) AgentConversation {
		return AgentConversation{Agent: "agy", ConversationID: id, SessionID: sessionID, BubbleID: bubbleID, Cwd: cwd, UpdatedAt: at}
	}

	t.Run("the terminal the hook names wins over the bubble", func(t *testing.T) {
		infos := []*session.SessionInfo{
			agentTerm("s1", "b1", "agy", `C:\w\b1`, base),
			agentTerm("s2", "b1", "agy", `C:\w\b1`, base),
		}
		got := conversationsBySession(infos, []AgentConversation{conv("c1", "s2", "b1", `C:\w\b1`, base.Add(time.Minute))})
		if len(got) != 1 || got["s2"].ConversationID != "c1" {
			t.Fatalf("want c1 on s2, got %+v", got)
		}
	})

	t.Run("a shell terminal the hook names becomes an agent terminal", func(t *testing.T) {
		infos := []*session.SessionInfo{agentTerm("s1", "b1", "shell", `C:\w\b1`, base)}
		got := conversationsBySession(infos, []AgentConversation{conv("c1", "s1", "", "", base.Add(time.Minute))})
		if got["s1"].ConversationID != "c1" {
			t.Fatalf("want c1 on s1, got %+v", got)
		}
	})

	t.Run("an unknown terminal ID is never guessed by bubble", func(t *testing.T) {
		infos := []*session.SessionInfo{agentTerm("s1", "b1", "agy", `C:\w\b1`, base)}
		got := conversationsBySession(infos, []AgentConversation{conv("c1", "other-orbit", "b1", `C:\w\b1`, base.Add(time.Minute))})
		if len(got) != 0 {
			t.Fatalf("want no match, got %+v", got)
		}
	})

	t.Run("without a terminal ID, the only agy terminal of the bubble", func(t *testing.T) {
		infos := []*session.SessionInfo{
			agentTerm("s1", "b1", "agy", `C:\w\b1`, base),
			agentTerm("s2", "b1", "server", `C:\w\b1`, base),
			agentTerm("s3", "b1", "claude", `C:\w\b1`, base),
		}
		got := conversationsBySession(infos, []AgentConversation{conv("c1", "", "b1", `C:\w\b1`, base.Add(time.Minute))})
		if len(got) != 1 || got["s1"].ConversationID != "c1" {
			t.Fatalf("want c1 on s1 only, got %+v", got)
		}
	})

	t.Run("two agy terminals in a bubble: the one in the same folder, else none", func(t *testing.T) {
		infos := []*session.SessionInfo{
			agentTerm("s1", "b1", "agy", `C:\w\b1`, base),
			agentTerm("s2", "b1", "agy", `C:\w\b1\scraper`, base),
		}
		got := conversationsBySession(infos, []AgentConversation{conv("c1", "", "b1", `C:\w\b1\scraper`, base.Add(time.Minute))})
		if len(got) != 1 || got["s2"].ConversationID != "c1" {
			t.Fatalf("want c1 on s2, got %+v", got)
		}
		got = conversationsBySession(infos, []AgentConversation{conv("c2", "", "b1", `C:\elsewhere`, base.Add(time.Minute))})
		if len(got) != 0 {
			t.Fatalf("an ambiguous conversation must stay unmatched, got %+v", got)
		}
	})

	t.Run("a bubble guess never takes a terminal from the conversation that names it", func(t *testing.T) {
		// s0 (opened before terminal IDs) just closed after its last event; s1 is now the only agy
		// terminal of the bubble, so s0's newer conversation would be guessed onto it.
		closed := agentTerm("s0", "b1", "agy", `C:\w\b1`, base)
		closed.IsRunning = false
		infos := []*session.SessionInfo{closed, agentTerm("s1", "b1", "agy", `C:\w\b1`, base)}
		convs := []AgentConversation{ // newest first
			conv("from-s0", "", "b1", `C:\w\b1`, base.Add(2*time.Minute)),
			conv("from-s1", "s1", "b1", `C:\w\b1`, base.Add(time.Minute)),
		}
		got := conversationsBySession(infos, convs)
		if len(got) != 1 || got["s1"].ConversationID != "from-s1" {
			t.Fatalf("want from-s1 on s1, got %+v", got)
		}
	})

	t.Run("each terminal keeps its newest conversation", func(t *testing.T) {
		infos := []*session.SessionInfo{agentTerm("s1", "b1", "agy", `C:\w\b1`, base)}
		convs := []AgentConversation{ // newest first, as agentStore.list returns them
			conv("new", "s1", "b1", "", base.Add(2*time.Minute)),
			conv("old", "s1", "b1", "", base.Add(time.Minute)),
		}
		if got := conversationsBySession(infos, convs); got["s1"].ConversationID != "new" {
			t.Fatalf("want the newest conversation, got %+v", got)
		}
	})

	t.Run("a conversation older than the terminal belongs to an earlier one", func(t *testing.T) {
		infos := []*session.SessionInfo{agentTerm("s1", "b1", "agy", `C:\w\b1`, base)}
		got := conversationsBySession(infos, []AgentConversation{conv("c1", "", "b1", "", base.Add(-time.Minute))})
		if len(got) != 0 {
			t.Fatalf("want no match, got %+v", got)
		}
	})
}

func TestFillAgentStates(t *testing.T) {
	s := &Server{agents: newAgentStore(10), reports: newAgentReportStore(10), agentTracker: agentstate.NewTracker()}
	now := time.Now()
	created := now.Add(-time.Hour)
	quiet := now.Add(-time.Minute)
	agy := agentTerm("agy-1", "b1", "agy", `C:\w\b1`, created)
	agy.LastOutputAt = &quiet
	claude := agentTerm("claude-1", "b2", "claude", `C:\w\b2`, created)
	claude.LastOutputAt = &now
	shell := agentTerm("shell-1", "b1", "shell", `C:\w\b1`, created)
	exited := agentTerm("agy-2", "b3", "agy", `C:\w\b3`, created)
	exited.IsRunning = false

	s.agents.apply(agenthook.Event{Agent: "agy", Event: "PreInvocation", ConversationID: "c1", SessionID: "agy-1", At: now.Add(-30 * time.Second)}, "b1")

	infos := []*session.SessionInfo{agy, claude, shell, exited}
	s.fillAgentStates(infos, now, true)

	if agy.AgentState != agentstate.Working || agy.StateReason != agentstate.ReasonHookRunning {
		t.Fatalf("agy terminal: the hook must win over its quiet output, got %+v", agy)
	}
	if agy.StateSince == nil || !agy.StateSince.Equal(now.Add(-30*time.Second)) {
		t.Fatalf("agy terminal: want since the turn started, got %v", agy.StateSince)
	}
	if claude.AgentState != agentstate.Working || claude.StateReason != agentstate.ReasonOutput {
		t.Fatalf("claude terminal without hooks: want working from output, got %+v", claude)
	}
	if shell.AgentState != "" || shell.StateSince != nil {
		t.Fatalf("a plain shell has no agent state, got %+v", shell)
	}
	if exited.AgentState != agentstate.Offline {
		t.Fatalf("exited agent terminal: want offline, got %+v", exited)
	}

	// A tool call starts: working while the terminal writes, needs you once it goes silent.
	s.agents.apply(agenthook.Event{Agent: "agy", Event: "PreToolUse", ConversationID: "c1", SessionID: "agy-1", Tool: "run_command", At: now.Add(-20 * time.Second)}, "b1")
	writing := now.Add(-time.Second)
	agy.LastOutputAt = &writing
	s.fillAgentStates(infos, now, true)
	if agy.AgentState != agentstate.Working || agy.StateReason != agentstate.ReasonHookTool || agy.AgentTool != "run_command" {
		t.Fatalf("tool call over a writing terminal: want working, got %+v", agy)
	}
	prompt := now.Add(-15 * time.Second)
	agy.LastOutputAt = &prompt
	s.fillAgentStates(infos, now, true)
	if agy.AgentState != agentstate.NeedsYou || agy.StateReason != agentstate.ReasonHookPrompt || agy.AgentTool != "run_command" {
		t.Fatalf("tool call over a silent terminal: want needs you, got %+v", agy)
	}
	if !agy.StateSince.Equal(prompt) {
		t.Fatalf("prompt: want since the output stopped, got %v", agy.StateSince)
	}

	// The turn ends: the state follows the hook.
	s.agents.apply(agenthook.Event{Agent: "agy", Event: "Stop", ConversationID: "c1", SessionID: "agy-1", At: now.Add(-10 * time.Second)}, "b1")
	s.fillAgentStates(infos, now, true)
	if agy.AgentState != agentstate.Waiting || !agy.StateSince.Equal(now.Add(-10*time.Second)) {
		t.Fatalf("after Stop: want waiting since the Stop, got %+v since %v", agy, agy.StateSince)
	}
}

// TestFillAgentStates_AgyBackgroundCommand replays what agy 1.6.5 sent for a command it moved to the
// background: the turn ends with fullyIdle false while the command runs, and once it finishes agy
// sends PostToolUse for it, resumes on its own and ends fully idle.
func TestFillAgentStates_AgyBackgroundCommand(t *testing.T) {
	s := &Server{agents: newAgentStore(10), reports: newAgentReportStore(10), agentTracker: agentstate.NewTracker()}
	now := time.Now()
	agy := agentTerm("agy-1", "b1", "agy", `C:\w\b1`, now.Add(-time.Hour))
	silent := now.Add(-40 * time.Second) // agy redraws nothing while the command runs in the background
	agy.LastOutputAt = &silent
	infos := []*session.SessionInfo{agy}
	no, yes := false, true
	ev := func(name, tool, call string, idle *bool, at time.Time) agenthook.Event {
		return agenthook.Event{Agent: "agy", Event: name, ConversationID: "c1", SessionID: "agy-1", Tool: tool, ToolCallID: call, FullyIdle: idle, At: at}
	}

	turn := now.Add(-time.Minute)
	s.agents.apply(ev("PreInvocation", "", "", nil, turn), "b1")
	s.agents.apply(ev("PreToolUse", "run_command", "call-1", nil, now.Add(-55*time.Second)), "b1")
	s.agents.apply(ev("PreInvocation", "", "", nil, now.Add(-44*time.Second)), "b1")
	s.agents.apply(ev("Stop", "", "", &no, now.Add(-42*time.Second)), "b1")
	s.fillAgentStates(infos, now, true)
	if agy.AgentState != agentstate.Working || agy.StateReason != agentstate.ReasonHookBackground {
		t.Fatalf("turn ended with the command in the background: want working, got %+v", agy)
	}
	if !agy.StateSince.Equal(turn) {
		t.Fatalf("background command: want working since the turn started, got %v", agy.StateSince)
	}

	// The command finishes: agy reports it and resumes on its own, then ends fully idle.
	s.agents.apply(ev("PostToolUse", "run_command", "call-1", nil, now.Add(-3*time.Second)), "b1")
	s.fillAgentStates(infos, now, true)
	if agy.AgentState != agentstate.Working || agy.StateReason != agentstate.ReasonHookRunning {
		t.Fatalf("background command finished: want working on the agent's new turn, got %+v", agy)
	}
	s.agents.apply(ev("PreInvocation", "", "", nil, now.Add(-2*time.Second)), "b1")
	s.agents.apply(ev("Stop", "", "", &yes, now.Add(-time.Second)), "b1")
	s.fillAgentStates(infos, now, true)
	if agy.AgentState != agentstate.Waiting || agy.StateReason != agentstate.ReasonHookTurnEnded {
		t.Fatalf("turn ended fully idle: want waiting, got %+v", agy)
	}
}

// Claude Code's SessionStart (startup, resume, /clear) leaves its terminal waiting like a turn that
// ended; the reason tells them apart, so the phone alerts only on a turn that ended.
func TestFillAgentStates_ClaudeSessionStartIsNoTurnEnd(t *testing.T) {
	s := &Server{agents: newAgentStore(10), reports: newAgentReportStore(10), agentTracker: agentstate.NewTracker()}
	now := time.Now()
	claude := agentTerm("claude-1", "b1", "claude", `C:\w\b1`, now.Add(-time.Hour))
	quiet := now.Add(-time.Minute)
	claude.LastOutputAt = &quiet
	infos := []*session.SessionInfo{claude}
	ev := func(name, source string, at time.Time) agenthook.Event {
		return agenthook.Event{Agent: "claude", Event: name, Source: source, ConversationID: "c1", SessionID: "claude-1", At: at}
	}
	want := func(step, state, reason string) {
		t.Helper()
		s.fillAgentStates(infos, now, true)
		if claude.AgentState != state || claude.StateReason != reason {
			t.Fatalf("%s: want %s/%s, got %s/%s", step, state, reason, claude.AgentState, claude.StateReason)
		}
	}

	s.agents.apply(ev("SessionStart", "startup", now.Add(-50*time.Second)), "b1")
	want("started", agentstate.Waiting, agentstate.ReasonHookSessionStart)
	s.agents.apply(ev("UserPromptSubmit", "", now.Add(-40*time.Second)), "b1")
	s.agents.apply(ev("Stop", "", now.Add(-30*time.Second)), "b1")
	want("turn ended", agentstate.Waiting, agentstate.ReasonHookTurnEnded)
	s.agents.apply(ev("SessionStart", "clear", now.Add(-20*time.Second)), "b1")
	want("/clear", agentstate.Waiting, agentstate.ReasonHookSessionStart)
}

func TestAgentStatesFingerprint(t *testing.T) {
	a := &session.SessionInfo{ID: "a", AgentState: agentstate.Working, StateReason: agentstate.ReasonHookTool, AgentTool: "read_file"}
	b := &session.SessionInfo{ID: "b"} // not an agent terminal
	before := agentStatesFingerprint([]*session.SessionInfo{a, b})
	a.AgentTool = "run_command"
	if agentStatesFingerprint([]*session.SessionInfo{a, b}) == before {
		t.Fatal("a new tool must change the fingerprint")
	}
	a.AgentTool, a.AgentDialog = "read_file", agentstate.DialogQuestion
	if agentStatesFingerprint([]*session.SessionInfo{a, b}) == before {
		t.Fatal("a new dialog must change the fingerprint")
	}
	since := time.Now()
	a.AgentDialog, a.StateSince = "", &since
	if agentStatesFingerprint([]*session.SessionInfo{a, b}) != before {
		t.Fatal("only state, reason, tool, dialog and summary count; since does not")
	}
}

// The agent of a terminal is the CLI whose hook reports from inside it, whatever the terminal was
// opened as: Claude Code started by hand in a plain shell, or in a restored agy terminal.
func TestFillAgentStates_AgentIsTheCLIThatReports(t *testing.T) {
	s := &Server{agents: newAgentStore(10), reports: newAgentReportStore(10), agentTracker: agentstate.NewTracker()}
	now := time.Now()
	created := now.Add(-time.Hour)
	shell := agentTerm("shell-1", "b1", "shell", `C:\w\b1`, created)
	restored := agentTerm("agy-1", "b2", "agy", `C:\w\b2`, created)
	agy := agentTerm("agy-2", "b3", "agy", `C:\w\b3`, created)
	s.agents.apply(agenthook.Event{Agent: "claude", Event: "UserPromptSubmit", ConversationID: "c1", SessionID: "shell-1", At: now.Add(-time.Minute)}, "b1")
	s.agents.apply(agenthook.Event{Agent: "claude", Event: "UserPromptSubmit", ConversationID: "c2", SessionID: "agy-1", At: now.Add(-time.Minute)}, "b2")

	s.fillAgentStates([]*session.SessionInfo{shell, restored, agy}, now, true)
	for _, c := range []struct {
		in   *session.SessionInfo
		want string
	}{{shell, "claude"}, {restored, "claude"}, {agy, "agy"}} {
		if c.in.Agent != c.want {
			t.Errorf("terminal %s (role %s): agent %q, want %q", c.in.ID, c.in.Role, c.in.Agent, c.want)
		}
	}
}
