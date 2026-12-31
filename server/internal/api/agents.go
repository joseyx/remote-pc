package api

import (
	"encoding/json"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"orbit/internal/agenthook"
	"orbit/internal/agentstate"
)

const (
	maxAgentConversations = 200
	maxHookEventBody      = 64 << 10
)

// AgentConversation is the latest hook-reported state of one agent conversation.
type AgentConversation struct {
	Agent             string    `json:"agent"`
	ConversationID    string    `json:"conversationId"`
	SessionID         string    `json:"sessionId,omitempty"` // the Orbit terminal the CLI runs in, when its hook knows it
	BubbleID          string    `json:"bubbleId,omitempty"`
	Cwd               string    `json:"cwd,omitempty"`
	TranscriptPath    string    `json:"transcriptPath,omitempty"`
	HookState         string    `json:"hookState"`
	PendingTool       string    `json:"pendingTool,omitempty"`
	LastEvent         string    `json:"lastEvent"`
	TerminationReason string    `json:"terminationReason,omitempty"`
	FullyIdle         *bool     `json:"fullyIdle,omitempty"`
	LastError         string    `json:"lastError,omitempty"`
	StartedAt         time.Time `json:"startedAt"`
	TurnStartedAt     time.Time `json:"turnStartedAt"`
	// PromptAt is when the prompt of HookPrompt opened. It stays put while other events of the turn
	// (a parallel tool finishing) move UpdatedAt; zero in the other states.
	PromptAt  time.Time `json:"promptAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// PromptQuestion: the prompt of HookPrompt asks the user a question for an MCP server (Claude
	// Code's elicitation dialog), not for permission. It names no tool, so only the event tells.
	// False in the other states, like PromptAt.
	PromptQuestion bool `json:"promptQuestion,omitempty"`
	// SessionStarted: the conversation waits at a fresh prompt because the CLI started, resumed or
	// cleared its session (Claude Code's SessionStart), not because a turn ended.
	SessionStarted bool `json:"sessionStarted,omitempty"`

	// openCalls holds the IDs of the tool calls started and not yet finished in the current turn,
	// and callsUntracked whether one of them could not be recorded (no ID, or past maxOpenCalls).
	// Only apply touches them, under agentStore.mu; copies of the struct never read them.
	openCalls      map[string]bool
	callsUntracked bool
}

// maxOpenCalls bounds openCalls, in case a CLI never reports the end of some calls (Claude Code
// reports none for a call the user denies).
const maxOpenCalls = 64

// agentStore keeps the latest state of each agent conversation in memory only: after a restart the
// next hook event of a live conversation brings it back.
type agentStore struct {
	mu    sync.Mutex
	convs map[string]*AgentConversation
	max   int
}

func newAgentStore(max int) *agentStore {
	return &agentStore{convs: make(map[string]*AgentConversation), max: max}
}

// apply records ev for its conversation. An event older than the last one applied (hooks of one
// conversation run in order, but their HTTP calls could land out of order) is ignored.
func (st *agentStore) apply(ev agenthook.Event, bubbleID string) AgentConversation {
	st.mu.Lock()
	defer st.mu.Unlock()
	key := ev.Agent + "/" + ev.ConversationID
	c, ok := st.convs[key]
	if !ok {
		c = &AgentConversation{Agent: ev.Agent, ConversationID: ev.ConversationID, StartedAt: ev.At, UpdatedAt: ev.At}
		st.convs[key] = c
		st.evictLocked(key)
	} else if ev.At.Before(c.UpdatedAt) {
		return *c
	}
	if ev.SessionID != "" {
		c.SessionID = ev.SessionID
	}
	if bubbleID != "" {
		c.BubbleID = bubbleID
	}
	if ev.Cwd != "" {
		c.Cwd = ev.Cwd
	}
	if ev.TranscriptPath != "" {
		c.TranscriptPath = ev.TranscriptPath
	}
	c.LastEvent = ev.Event
	c.UpdatedAt = ev.At
	prev := c.HookState
	switch ev.Event {
	case "SessionStart":
		switch {
		case ev.Agent != agenthook.AgentClaude:
			c.HookState, c.PendingTool, c.TerminationReason, c.FullyIdle = agentstate.HookRunning, "", "", nil
		case ev.Source != "compact":
			// Claude Code starts (or resumes, or clears) at its prompt, waiting for the user. A
			// compaction can happen mid-turn, so it changes nothing.
			c.HookState, c.PendingTool, c.TerminationReason, c.FullyIdle, c.LastError = agentstate.HookTurnEnded, "", "", nil, ""
			// No turn yet: a report of the turn before (a resumed conversation's done) is stale.
			c.SessionStarted, c.TurnStartedAt = true, time.Time{}
		}
	case "PreInvocation", "UserPromptSubmit":
		c.HookState, c.PendingTool, c.TerminationReason, c.FullyIdle = agentstate.HookRunning, "", "", nil
		c.openCalls, c.callsUntracked = nil, false // a new turn (or agy model call) starts with no call running
	case "PreToolUse":
		c.HookState, c.PendingTool = agentstate.HookToolPending, ev.Tool
		c.openCall(ev.ToolCallID)
	case "PermissionRequest":
		c.HookState, c.PendingTool, c.PromptAt, c.PromptQuestion = agentstate.HookPrompt, ev.Tool, ev.At, false
	case "Notification":
		// Claude Code: a permission prompt still open after about 6 s (the fallback for a missed
		// PermissionRequest; an open prompt keeps its time), or an MCP server asking the user.
		switch ev.NotificationType {
		case "permission_prompt":
			if prev != agentstate.HookPrompt {
				c.HookState, c.PromptAt = agentstate.HookPrompt, ev.At
			}
		case "elicitation_dialog":
			c.HookState, c.PendingTool, c.PromptAt, c.PromptQuestion = agentstate.HookPrompt, "", ev.At, true
		}
	case "PostToolUse", "PostToolUseFailure":
		delete(c.openCalls, ev.ToolCallID)
		// Tools run in parallel, and a prompt does not say which call it is for (Claude Code's
		// PermissionRequest has no call ID): it stays open while any call does, while a call may be
		// running that was not recorded, and when the call that finished cannot be told apart.
		if prev != agentstate.HookPrompt || (ev.ToolCallID != "" && len(c.openCalls) == 0 && !c.callsUntracked) {
			c.HookState, c.PendingTool = agentstate.HookRunning, ""
		}
		c.LastError = ev.Error
	case "Stop", "StopFailure", "Interrupt":
		c.HookState, c.PendingTool, c.SessionStarted = agentstate.HookTurnEnded, "", false
		c.TerminationReason, c.FullyIdle, c.LastError = ev.TerminationReason, ev.FullyIdle, ev.Error
		if ev.Event == "StopFailure" && c.LastError == "" {
			c.LastError = "el turno terminó por un error de la API"
		}
	}
	if c.HookState == "" {
		c.HookState = agentstate.HookRunning
	}
	if c.HookState != agentstate.HookTurnEnded {
		c.SessionStarted = false // a turn is running now
	}
	if c.HookState != agentstate.HookPrompt {
		c.PromptAt, c.PromptQuestion = time.Time{}, false
	}
	if c.HookState == agentstate.HookTurnEnded {
		c.openCalls, c.callsUntracked = nil, false // a turn that ended has no call left running
	}
	// A turn starts with the first event after the previous one ended (agy sends PreInvocation
	// before every model call of a turn, not only the first).
	if c.HookState != agentstate.HookTurnEnded && (prev == "" || prev == agentstate.HookTurnEnded) {
		c.TurnStartedAt = ev.At
	}
	return *c
}

// openCall records a started tool call by its ID. A call without an ID, or past maxOpenCalls,
// cannot be followed to its end, which callsUntracked notes for the rest of the turn.
func (c *AgentConversation) openCall(id string) {
	if id == "" || (len(c.openCalls) >= maxOpenCalls && !c.openCalls[id]) {
		c.callsUntracked = true
		return
	}
	if c.openCalls == nil {
		c.openCalls = make(map[string]bool)
	}
	c.openCalls[id] = true
}

// evictLocked drops the conversations updated longest ago once the store is over its limit, never
// the one being recorded (keep).
func (st *agentStore) evictLocked(keep string) {
	for len(st.convs) > st.max {
		var oldestKey string
		var oldest time.Time
		for k, c := range st.convs {
			if k == keep {
				continue
			}
			if oldestKey == "" || c.UpdatedAt.Before(oldest) {
				oldestKey, oldest = k, c.UpdatedAt
			}
		}
		delete(st.convs, oldestKey)
	}
}

// list returns every conversation, most recently updated first.
func (st *agentStore) list() []AgentConversation {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]AgentConversation, 0, len(st.convs))
	for _, c := range st.convs {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

// handleAgentHookEvent receives the events `orbit hook` forwards from agent CLIs.
func (s *Server) handleAgentHookEvent(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxHookEventBody)
	var ev agenthook.Event
	if err := json.NewDecoder(r.Body).Decode(&ev); err != nil {
		writeJSONError(w, http.StatusBadRequest, "evento de hook inválido")
		return
	}
	if ev.Agent != agenthook.AgentAgy && ev.Agent != agenthook.AgentClaude {
		writeJSONError(w, http.StatusBadRequest, "agente desconocido")
		return
	}
	if strings.TrimSpace(ev.Event) == "" || strings.TrimSpace(ev.ConversationID) == "" {
		writeJSONError(w, http.StatusBadRequest, "faltan event o conversationId")
		return
	}
	now := time.Now()
	if ev.At.IsZero() || ev.At.After(now.Add(time.Minute)) {
		ev.At = now
	}
	s.agents.apply(ev, s.bubbleIDForAgent(ev))
	s.events.publish(eventKindAgents)
	// The terminals carry the computed state, so pages that list them refresh too.
	s.events.publish(eventKindSessions)
	w.WriteHeader(http.StatusNoContent)
}

// bubbleIDForAgent finds the bubble an agent works in from its working directory, falling back to
// its workspace folders.
func (s *Server) bubbleIDForAgent(ev agenthook.Event) string {
	dirs := append([]string{ev.Cwd}, ev.WorkspacePaths...)
	for _, d := range dirs {
		if b := s.bubbleMgr.BubbleForDir(d); b != nil {
			return b.ID
		}
	}
	return ""
}

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{"conversations": s.agents.list()}); err != nil {
		// The header is already sent: log the failed write instead of answering again.
		log.Printf("[agents] no se pudo escribir la lista de agentes: %v", err)
	}
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]string{"error": msg}); err != nil {
		log.Printf("[agents] no se pudo escribir la respuesta de error %d: %v", status, err)
	}
}
