package api

import (
	"net/http"

	"orbit/internal/attention"
	"orbit/internal/bubble"
	"orbit/internal/clickup"
	"orbit/internal/session"
)

// handleAttention serves Orbit 2.0's attention inbox: everything that waits on the user, most
// urgent first (permission prompts, questions, finished and stuck agents, ClickUp mentions). Each
// agent item carries the dialog its terminal shows, or the end of its screen.
func (s *Server) handleAttention(w http.ResponseWriter, r *http.Request) {
	items := s.attentionItems()
	writeJSONStatus(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
}

func (s *Server) attentionItems() []attention.Item {
	screenOf := func(id string) []string {
		if sess, ok := s.manager.GetSession(id); ok {
			return sess.ScreenLines()
		}
		return nil
	}
	var mentions []clickup.Mention
	if s.clickupStore != nil && s.pluginMgr.IsEnabled(clickupPluginID) {
		mentions = s.clickupStore.Mentions(clickup.MentionFilter{Limit: clickupListLimit})
	}
	return buildAttention(s.listSessionsWithAgentStates(), screenOf, s.bubbleMgr.GetBubble, mentions)
}

// buildAttention makes the inbox from the terminal list (with its agent states filled in), each
// terminal's screen, the bubbles and the pending ClickUp mentions.
func buildAttention(infos []*session.SessionInfo, screenOf func(id string) []string,
	bubbleOf func(id string) (*bubble.Bubble, bool), mentions []clickup.Mention) []attention.Item {
	items := []attention.Item{}
	for _, in := range infos {
		if in.AgentState == "" {
			continue // not an agent terminal
		}
		t := attention.Terminal{
			SessionID:   in.ID,
			SessionName: in.Name,
			BubbleID:    in.BubbleID,
			Agent:       in.Agent,
			State:       in.AgentState,
			Reason:      in.StateReason,
			Tool:        in.AgentTool,
			Summary:     in.AgentSummary,
			Detail:      in.StateDetail,
		}
		if in.StateSince != nil {
			t.Since = *in.StateSince
		}
		if b, ok := bubbleOf(in.BubbleID); ok && in.BubbleID != "" {
			t.BubbleName, t.Workspace = b.Name, string(b.Workspace)
		}
		if !attention.InInbox(t.State, t.Reason) {
			continue // most terminals: working or offline, so their screens are not read
		}
		t.Screen = screenOf(in.ID)
		if it, ok := attention.FromTerminal(t); ok {
			items = append(items, it)
		}
	}
	for _, m := range mentions {
		if !m.Pending() {
			continue
		}
		since := m.Date
		if since.IsZero() {
			since = m.DetectedAt
		}
		items = append(items, attention.Item{
			Kind:    attention.KindMention,
			ID:      "clickup:" + m.CommentID,
			Since:   since,
			Summary: m.TaskName,
			Mention: m,
		})
	}
	attention.Sort(items)
	return items
}
