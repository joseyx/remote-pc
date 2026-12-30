package api

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"orbit/internal/agentstate"
	"orbit/internal/bubble"
	"orbit/internal/session"
)

const (
	maxAgentReports    = 500
	maxReportBody      = 8 << 10
	maxReportSummary   = 280 // runes: one line on a card
	reportSummaryClips = "…"
)

// agentReportStore keeps the latest report_status of each terminal, in memory only: an agent
// reports again on its next step, and its terminal's state does not depend on old reports.
type agentReportStore struct {
	mu        sync.Mutex
	bySession map[string]agentstate.Report
	max       int
}

func newAgentReportStore(max int) *agentReportStore {
	return &agentReportStore{bySession: make(map[string]agentstate.Report), max: max}
}

func (st *agentReportStore) set(sessionID string, r agentstate.Report) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.bySession[sessionID] = r
	for len(st.bySession) > st.max { // drop the oldest; the terminal list prunes the rest
		var oldestID string
		var oldest time.Time
		for id, o := range st.bySession {
			if id != sessionID && (oldestID == "" || o.At.Before(oldest)) {
				oldestID, oldest = id, o.At
			}
		}
		delete(st.bySession, oldestID)
	}
}

// all returns a copy of every report, by terminal.
func (st *agentReportStore) all() map[string]agentstate.Report {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make(map[string]agentstate.Report, len(st.bySession))
	for id, r := range st.bySession {
		out[id] = r
	}
	return out
}

// retain forgets the reports of terminals that are gone.
func (st *agentReportStore) retain(keep map[string]bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for id := range st.bySession {
		if !keep[id] {
			delete(st.bySession, id)
		}
	}
}

// agentReportRequest is what Orbit's MCP tool report_status sends: the agent's state and summary,
// and where it runs, so the daemon can find its terminal.
type agentReportRequest struct {
	SessionID string `json:"sessionId"` // ORBIT_SESSION_ID, when the CLI passed it on to its MCP server
	Cwd       string `json:"cwd"`       // the MCP server's working folder, for the bubble fallback
	State     string `json:"state"`
	Summary   string `json:"summary"`
}

// cleanReportSummary makes the summary one line of at most maxReportSummary runes.
func cleanReportSummary(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > maxReportSummary {
		r := []rune(s)
		s = strings.TrimSpace(string(r[:maxReportSummary-1])) + reportSummaryClips
	}
	return s
}

// reportTarget finds the terminal a report comes from: the one it names, if Orbit has it running;
// or else the only running agent terminal of the bubble its folder belongs to; or else the only
// one, in that bubble or outside any, that runs in that very folder.
func reportTarget(infos []*session.SessionInfo, sessionID, bubbleID, cwd string) *session.SessionInfo {
	if sessionID != "" {
		for _, in := range infos {
			if in.ID == sessionID && in.IsRunning {
				return in
			}
		}
	}
	var agents []*session.SessionInfo
	for _, in := range infos {
		if in.IsRunning && agentRole(in) != "" && (bubbleID == "" || in.BubbleID == bubbleID) {
			agents = append(agents, in)
		}
	}
	if bubbleID != "" && len(agents) == 1 {
		return agents[0]
	}
	if cwd == "" {
		return nil
	}
	var sameDir []*session.SessionInfo
	for _, in := range agents {
		if bubble.NormalizeDir(in.Cwd) == bubble.NormalizeDir(cwd) {
			sameDir = append(sameDir, in)
		}
	}
	if len(sameDir) == 1 {
		return sameDir[0]
	}
	return nil
}

// handleAgentReport receives the agent's own report (MCP report_status) and puts it on its
// terminal.
func (s *Server) handleAgentReport(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxReportBody)
	var req agentReportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "reporte inválido")
		return
	}
	state := strings.ToLower(strings.TrimSpace(req.State))
	switch state {
	case agentstate.ReportWorking, agentstate.ReportBlocked, agentstate.ReportDone:
	default:
		writeJSONError(w, http.StatusBadRequest, "estado inválido: usa working, blocked o done")
		return
	}
	summary := cleanReportSummary(req.Summary)
	if summary == "" {
		writeJSONError(w, http.StatusBadRequest, "falta summary: una línea sobre lo que haces, necesitas o terminaste")
		return
	}
	bubbleID := ""
	if req.Cwd != "" {
		if b := s.bubbleMgr.BubbleForDir(req.Cwd); b != nil {
			bubbleID = b.ID
		}
	}
	// Under the listing's lock: a listing that started before this report would otherwise prune it
	// as the report of a terminal it does not count as an agent's.
	s.agentStatesMu.Lock()
	target := reportTarget(s.manager.ListSessions(), strings.TrimSpace(req.SessionID), bubbleID, req.Cwd)
	if target != nil {
		s.reports.set(target.ID, agentstate.Report{State: state, Summary: summary, At: time.Now()})
	}
	s.agentStatesMu.Unlock()
	if target == nil {
		writeJSONError(w, http.StatusNotFound, "Orbit no encontró la terminal de este agente: el reporte no se guardó")
		return
	}
	s.events.publish(eventKindSessions)
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]string{
		"sessionId": target.ID,
		"name":      target.Name,
		"bubbleId":  target.BubbleID,
		"state":     state,
		"summary":   summary,
	}); err != nil {
		// The report is kept and the header is sent: log the failed write instead of answering again.
		log.Printf("[agents] no se pudo responder el reporte de %s: %v", target.ID, err)
	}
}
