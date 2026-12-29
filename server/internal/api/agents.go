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
)

// Hook states of an agent conversation, as its CLI's hooks report them. They are one of the
// signals behind the agent states of Orbit 2.0 (see docs/orbit-2.0/README.md): terminal output and
// the agent's own reports are combined with them elsewhere.
const (
	hookStateRunning     = "running"      // a turn is in progress
	hookStateToolPending = "tool_pending" // a tool call started and has not finished: running, or waiting on a permission prompt
	hookStateTurnEnded   = "turn_ended"   // the execution loop stopped; the agent waits for the user
)

const (
	maxAgentConversations = 200
	maxHookEventBody      = 64 << 10
)

// AgentConversation is the latest hook-reported state of one agent conversation.
type AgentConversation struct {
	Agent             string    `json:"agent"`
	ConversationID    string    `json:"conversationId"`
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
	UpdatedAt         time.Time `json:"updatedAt"`
}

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
	switch ev.Event {
	case "SessionStart", "PreInvocation", "UserPromptSubmit":
		c.HookState, c.PendingTool, c.TerminationReason, c.FullyIdle = hookStateRunning, "", "", nil
	case "PreToolUse":
		c.HookState, c.PendingTool = hookStateToolPending, ev.Tool
	case "PostToolUse":
		c.HookState, c.PendingTool, c.LastError = hookStateRunning, "", ev.Error
	case "Stop":
		c.HookState, c.PendingTool = hookStateTurnEnded, ""
		c.TerminationReason, c.FullyIdle, c.LastError = ev.TerminationReason, ev.FullyIdle, ev.Error
	}
	if c.HookState == "" {
		c.HookState = hookStateRunning
	}
	return *c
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
	if ev.Agent != agenthook.AgentAgy {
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
