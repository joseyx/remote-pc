package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"orbit/internal/agenthook"
	"orbit/internal/agentstate"
	"orbit/internal/session"
)

func TestReportTarget(t *testing.T) {
	created := time.Now().Add(-time.Hour)
	claude := agentTerm("claude-1", "b1", "claude", `C:\w\b1`, created)
	shell := agentTerm("shell-1", "b1", "shell", `C:\w\b1`, created)
	agyA := agentTerm("agy-a", "b2", "agy", `C:\w\b2`, created)
	agyB := agentTerm("agy-b", "b2", "agy", `C:\w\b2\api`, created)
	exited := agentTerm("agy-x", "b3", "agy", `C:\w\b3`, created)
	exited.IsRunning = false
	// Terminals outside any bubble.
	loose := agentTerm("claude-2", "", "claude", `C:\w\loose`, created)
	pairA := agentTerm("agy-p1", "", "agy", `C:\w\pair`, created)
	pairB := agentTerm("agy-p2", "", "agy", `C:\w\pair`, created)
	aloneShell := agentTerm("shell-2", "", "shell", `C:\w\alone`, created)
	infos := []*session.SessionInfo{claude, shell, agyA, agyB, exited, loose, pairA, pairB, aloneShell}

	for name, tc := range map[string]struct {
		sessionID, bubbleID, cwd string
		want                     *session.SessionInfo
	}{
		"the terminal the report names":                {sessionID: "shell-1", want: shell},
		"a named terminal wins over the bubble":        {sessionID: "agy-b", bubbleID: "b1", want: agyB},
		"an unknown terminal falls back to the bubble": {sessionID: "gone", bubbleID: "b1", cwd: `C:\w\b1`, want: claude},
		"the only agent terminal of the bubble":        {bubbleID: "b1", cwd: `C:\w\b1\sub`, want: claude},
		"two agents in the bubble: the one in the dir": {bubbleID: "b2", cwd: `C:\w\b2\api`, want: agyB},
		"two agents in the bubble and no matching dir": {bubbleID: "b2", cwd: `C:\w\b2\web`},
		"an exited terminal is not a target":           {sessionID: "agy-x", bubbleID: "b3"},
		"nothing to go on":                             {},
		"outside a bubble: the only agent in the dir":  {cwd: `C:\w\loose`, want: loose},
		"outside a bubble: two agents in the dir":      {cwd: `C:\w\pair`},
		"outside a bubble: a subfolder is not the dir": {cwd: `C:\w\loose\sub`},
		"outside a bubble: a plain shell is no target": {cwd: `C:\w\alone`},
	} {
		if got := reportTarget(infos, tc.sessionID, tc.bubbleID, tc.cwd); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestCleanReportSummary(t *testing.T) {
	if got := cleanReportSummary("  agregando\nreintentos \t al scraper  "); got != "agregando reintentos al scraper" {
		t.Fatalf("want one line, got %q", got)
	}
	long := cleanReportSummary(strings.Repeat("ñ", 500))
	if utf8.RuneCountInString(long) != maxReportSummary || !strings.HasSuffix(long, reportSummaryClips) {
		t.Fatalf("want %d runes ending in %q, got %d", maxReportSummary, reportSummaryClips, utf8.RuneCountInString(long))
	}
}

func postReport(t *testing.T, routes http.Handler, token string, req agentReportRequest) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/agents/reports", bytes.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	routes.ServeHTTP(rec, r)
	return rec
}

func TestAgentReports_ValidateAndNeedATerminal(t *testing.T) {
	srv, cleanup := setupTestServer(t)
	defer cleanup()
	routes := srv.Routes()
	ok := agentReportRequest{SessionID: "no-such-terminal", State: "done", Summary: "listo"}

	if rec := postReport(t, routes, "", ok); rec.Code != http.StatusUnauthorized {
		t.Fatalf("without a token: %d, want 401", rec.Code)
	}
	for name, bad := range map[string]agentReportRequest{
		"unknown state": {SessionID: "x", State: "finished", Summary: "listo"},
		"no summary":    {SessionID: "x", State: "done", Summary: "  \n "},
	} {
		if rec := postReport(t, routes, "test-secret-token", bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d, want 400", name, rec.Code)
		}
	}
	rec := postReport(t, routes, "test-secret-token", ok)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no se guardó") {
		t.Fatalf("a report from no terminal must say it was not kept: %d %s", rec.Code, rec.Body.String())
	}
}

func TestFillAgentStates_UsesTheAgentsReport(t *testing.T) {
	s := &Server{agents: newAgentStore(10), reports: newAgentReportStore(10), agentTracker: agentstate.NewTracker()}
	now := time.Now()
	created := now.Add(-time.Hour)
	claude := agentTerm("claude-1", "b1", "claude", `C:\w\b1`, created)
	quiet := now.Add(-time.Minute)
	claude.LastOutputAt = &quiet
	// A plain shell where the user ran an agent by hand: its report makes it an agent terminal.
	shell := agentTerm("shell-1", "b1", "shell", `C:\w\b1`, created)
	shell.LastOutputAt = &quiet
	infos := []*session.SessionInfo{claude, shell}

	s.agents.apply(agenthook.Event{Agent: "claude", Event: "UserPromptSubmit", ConversationID: "c1", SessionID: "claude-1", At: now.Add(-5 * time.Minute)}, "b1")
	s.reports.set("claude-1", agentstate.Report{State: agentstate.ReportWorking, Summary: "agregando reintentos", At: now.Add(-4 * time.Minute)})
	s.fillAgentStates(infos, now, true)
	if claude.AgentState != agentstate.Working || claude.AgentSummary != "agregando reintentos" {
		t.Fatalf("while the turn runs: want working with the summary, got %+v", claude)
	}

	s.reports.set("claude-1", agentstate.Report{State: agentstate.ReportDone, Summary: "reintentos listos, PR abierto", At: now.Add(-2 * time.Minute)})
	s.agents.apply(agenthook.Event{Agent: "claude", Event: "Stop", ConversationID: "c1", SessionID: "claude-1", At: now.Add(-90 * time.Second)}, "b1")
	s.reports.set("shell-1", agentstate.Report{State: agentstate.ReportBlocked, Summary: "falta la clave", At: now.Add(-70 * time.Second)})
	s.fillAgentStates(infos, now, true)
	if claude.AgentState != agentstate.Done || claude.StateReason != agentstate.ReasonReportDone || claude.AgentSummary != "reintentos listos, PR abierto" {
		t.Fatalf("after the turn ends on a done report: want done, got %+v", claude)
	}
	if shell.AgentState != agentstate.NeedsYou || shell.StateReason != agentstate.ReasonReportBlocked || shell.AgentSummary != "falta la clave" {
		t.Fatalf("a quiet shell whose agent reported blocked: want needs you, got %+v", shell)
	}

	// The next turn starts: the done report no longer counts.
	s.agents.apply(agenthook.Event{Agent: "claude", Event: "UserPromptSubmit", ConversationID: "c1", SessionID: "claude-1", At: now.Add(-10 * time.Second)}, "b1")
	s.fillAgentStates(infos, now, true)
	if claude.AgentState != agentstate.Working || claude.AgentSummary != "" {
		t.Fatalf("a new turn drops the last turn's report: got %+v", claude)
	}

	// A terminal that is gone loses its report.
	s.fillAgentStates([]*session.SessionInfo{claude}, now, true)
	if _, kept := s.reports.all()["shell-1"]; kept {
		t.Fatal("the report of a terminal that is gone must be dropped")
	}
}

// Resuming (or clearing) a Claude conversation that ended on a done report starts it afresh: the
// report belongs to the turn before, so the terminal waits at its prompt instead of being done again.
func TestFillAgentStates_ASessionStartDropsTheLastTurnsReport(t *testing.T) {
	for _, source := range []string{"resume", "clear"} {
		s := &Server{agents: newAgentStore(10), reports: newAgentReportStore(10), agentTracker: agentstate.NewTracker()}
		now := time.Now()
		claude := agentTerm("claude-1", "b1", "claude", `C:\w\b1`, now.Add(-time.Hour))
		quiet := now.Add(-time.Minute)
		claude.LastOutputAt = &quiet
		infos := []*session.SessionInfo{claude}
		ev := func(name string, at time.Time) agenthook.Event {
			return agenthook.Event{Agent: "claude", Event: name, ConversationID: "c1", SessionID: "claude-1", At: at}
		}

		s.agents.apply(ev("UserPromptSubmit", now.Add(-5*time.Minute)), "b1")
		s.reports.set("claude-1", agentstate.Report{State: agentstate.ReportDone, Summary: "listo", At: now.Add(-4 * time.Minute)})
		s.agents.apply(ev("Stop", now.Add(-3*time.Minute)), "b1")
		s.fillAgentStates(infos, now, true)
		if claude.AgentState != agentstate.Done {
			t.Fatalf("%s: the turn ended on a done report: want done, got %+v", source, claude)
		}

		started := ev("SessionStart", now.Add(-time.Minute))
		started.Source = source
		s.agents.apply(started, "b1")
		s.fillAgentStates(infos, now, true)
		if claude.AgentState != agentstate.Waiting || claude.StateReason != agentstate.ReasonHookSessionStart || claude.AgentSummary != "" {
			t.Fatalf("%s: the session starts afresh: want waiting/%s, got %+v", source, agentstate.ReasonHookSessionStart, claude)
		}
	}
}
