package api

import (
	"strings"
	"sync"
	"time"

	"orbit/internal/agenthook"
	"orbit/internal/agentstate"
	"orbit/internal/bubble"
	"orbit/internal/session"
)

// agentStateWatchInterval is how often the daemon recomputes the agent states to push the changes
// no other event announces, such as a turn going quiet long enough to count as stuck.
const agentStateWatchInterval = 5 * time.Second

// agentRole is the agent CLI an agent terminal was opened for, or "" for other terminals.
func agentRole(info *session.SessionInfo) string {
	switch info.Role {
	case agenthook.AgentClaude, agenthook.AgentAgy: // a terminal's role is the hook's agent name
		return info.Role
	}
	return ""
}

// conversationsBySession ties hook conversations to the terminals they run in. A conversation
// names its terminal when its hook ran inside one (ORBIT_SESSION_ID); one from a terminal opened
// before Orbit set that ID is matched by its bubble, if the bubble has a single running terminal
// of that agent (or a single one in the same folder). Each terminal keeps its newest conversation
// (convs come newest first), and never one older than the terminal itself.
//
// Conversations that name their terminal are placed first: a bubble guess must never take a
// terminal from the conversation that reports from inside it (an older terminal's agent that just
// closed would otherwise leave the bubble with one terminal and claim it).
func conversationsBySession(infos []*session.SessionInfo, convs []AgentConversation) map[string]AgentConversation {
	byID := make(map[string]*session.SessionInfo, len(infos))
	for _, in := range infos {
		byID[in.ID] = in
	}
	out := make(map[string]AgentConversation)
	place := func(c AgentConversation, target *session.SessionInfo) {
		if target == nil || c.UpdatedAt.Before(target.CreatedAt) {
			return
		}
		if _, taken := out[target.ID]; !taken {
			out[target.ID] = c
		}
	}
	for _, c := range convs {
		// A terminal of another Orbit (a dev build reporting here) is never guessed by bubble.
		if c.SessionID != "" {
			place(c, byID[c.SessionID])
		}
	}
	for _, c := range convs {
		if c.SessionID == "" && c.BubbleID != "" {
			place(c, soleAgentTerminal(infos, c))
		}
	}
	return out
}

func soleAgentTerminal(infos []*session.SessionInfo, c AgentConversation) *session.SessionInfo {
	var inBubble []*session.SessionInfo
	for _, in := range infos {
		if in.IsRunning && in.BubbleID == c.BubbleID && agentRole(in) == c.Agent {
			inBubble = append(inBubble, in)
		}
	}
	if len(inBubble) == 1 {
		return inBubble[0]
	}
	if c.Cwd == "" {
		return nil
	}
	var sameDir []*session.SessionInfo
	for _, in := range inBubble {
		if bubble.NormalizeDir(in.Cwd) == bubble.NormalizeDir(c.Cwd) {
			sameDir = append(sameDir, in)
		}
	}
	if len(sameDir) == 1 {
		return sameDir[0]
	}
	return nil
}

// fillAgentStates sets the agent state of every agent terminal in infos: those opened for an agent
// CLI and those whose hook reported from inside them. With prune, the tracker forgets terminals
// missing from infos, so pass true only with the full list.
func (s *Server) fillAgentStates(infos []*session.SessionInfo, now time.Time, prune bool) {
	convs := conversationsBySession(infos, s.agents.list())
	reports := s.reports.all()
	keep := make(map[string]bool, len(infos))
	for _, in := range infos {
		c, hasConv := convs[in.ID]
		rep, hasReport := reports[in.ID]
		if agentRole(in) == "" && !hasConv && !hasReport {
			continue
		}
		keep[in.ID] = true
		sig := agentstate.Signals{Running: in.IsRunning}
		if in.LastOutputAt != nil {
			sig.LastOutput = *in.LastOutputAt
		}
		if hasConv {
			sig.Hook = &agentstate.Hook{
				State:         c.HookState,
				Tool:          c.PendingTool,
				Error:         c.LastError,
				TurnStartedAt: c.TurnStartedAt,
				PromptAt:      c.PromptAt,
				Question:      c.PromptQuestion,
				UpdatedAt:     c.UpdatedAt,
				// agy says at Stop whether background tasks it started still run.
				Background: c.HookState == agentstate.HookTurnEnded && c.FullyIdle != nil && !*c.FullyIdle,
				// Claude Code's SessionStart leaves its terminal at a fresh prompt, with no turn run.
				SessionStart: c.HookState == agentstate.HookTurnEnded && c.SessionStarted,
			}
		}
		if hasReport {
			sig.Report = &rep
		}
		r := agentstate.Compute(sig, now, agentstate.DefaultConfig)
		since := s.agentTracker.Observe(in.ID, r, now)
		in.Agent = agentRole(in)
		if hasConv {
			in.Agent = c.Agent
		}
		in.AgentState, in.StateReason, in.AgentTool, in.StateDetail = r.State, r.Reason, r.Tool, r.Detail
		in.AgentDialog = r.Dialog
		in.AgentSummary = r.Summary
		in.StateSince = &since
	}
	if prune {
		s.agentTracker.Retain(keep)
		s.reports.retain(keep)
	}
}

// listSessionsWithAgentStates is the terminal list the API serves. One listing at a time, from the
// snapshot to the prune: a listing that took its snapshot before a terminal opened must not prune
// the tracker after a newer listing recorded that terminal, which would restart its "since".
func (s *Server) listSessionsWithAgentStates() []*session.SessionInfo {
	s.agentStatesMu.Lock()
	defer s.agentStatesMu.Unlock()
	infos := s.manager.ListSessions()
	s.fillAgentStates(infos, time.Now(), true)
	return infos
}

// agentStateWatcher pushes a sessions hint when an agent state changes on its own, with no event
// behind it (working becomes stuck after a long silence). Hook events and terminal activity
// already push their own hints.
type agentStateWatcher struct {
	stop chan struct{}
	done chan struct{}
	once sync.Once
}

func (s *Server) startAgentStateWatcher() {
	w := &agentStateWatcher{stop: make(chan struct{}), done: make(chan struct{})}
	s.agentWatcher = w
	go func() {
		defer close(w.done)
		ticker := time.NewTicker(agentStateWatchInterval)
		defer ticker.Stop()
		last, seen := "", false
		for {
			select {
			case <-w.stop:
				return
			case <-ticker.C:
				fp := agentStatesFingerprint(s.listSessionsWithAgentStates())
				if seen && fp != last {
					s.events.publish(eventKindSessions)
				}
				last, seen = fp, true
			}
		}
	}()
}

func (s *Server) stopAgentStateWatcher() {
	w := s.agentWatcher
	if w == nil {
		return
	}
	w.once.Do(func() { close(w.stop) })
	<-w.done
}

// agentStatesFingerprint changes whenever a terminal's state, reason, tool, dialog or summary does.
func agentStatesFingerprint(infos []*session.SessionInfo) string {
	var b strings.Builder
	for _, in := range infos {
		if in.AgentState == "" {
			continue
		}
		b.WriteString(in.ID)
		b.WriteByte(':')
		b.WriteString(in.AgentState)
		b.WriteByte(':')
		b.WriteString(in.StateReason)
		b.WriteByte(':')
		b.WriteString(in.AgentTool)
		b.WriteByte(':')
		b.WriteString(in.AgentDialog)
		b.WriteByte(':')
		b.WriteString(in.AgentSummary)
		b.WriteByte('|')
	}
	return b.String()
}
