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
	// Every pending mention: the store keeps them newest first and cuts a limit from the top, which
	// would drop the ones waiting longest, those the inbox shows first. The store bounds them.
	var mentions []clickup.Mention
	if s.clickupStore != nil && s.pluginMgr.IsEnabled(clickupPluginID) {
		mentions = s.clickupStore.Mentions(clickup.MentionFilter{})
	}
	return readAttention(s.listSessionsWithAgentStates, screenOf, s.bubbleMgr.GetBubble, mentions)
}

// attentionReads bounds how many times readAttention reads the screens of terminals whose states
// keep changing under it.
const attentionReads = 3

// readAttention makes the inbox from the terminal list with its agent states (list), the screens,
// the bubbles and the mentions. Each screen is read after the states, and a terminal can move on
// in between (its prompt answered, the next one open): its item would then pair the dialog shown
// now with an ID that names the one before, and an answer names the ID. So the states are read
// again after the screens, and the items they no longer make are made again from them. A terminal
// that keeps changing goes out without what its screen showed.
func readAttention(list func() []*session.SessionInfo, screenOf func(id string) []string,
	bubbleOf func(id string) (*bubble.Bubble, bool), mentions []clickup.Mention) []attention.Item {
	infos := list()
	for read := 1; ; read++ {
		items := buildAttention(infos, screenOf, bubbleOf, mentions)
		infos = list()
		stale := staleItems(items, infos)
		if len(stale) == 0 {
			return items
		}
		if read == attentionReads {
			for i := range items {
				if stale[items[i].ID] {
					items[i].Prompt, items[i].Tail = nil, nil
				}
			}
			return items
		}
	}
}

// staleItems returns the IDs of the terminal items that infos no longer make: their terminal
// closed, left the inbox, or entered a state since (an item's ID changes with each, see
// attention.FromTerminal).
func staleItems(items []attention.Item, infos []*session.SessionInfo) map[string]bool {
	now := make(map[string]*session.SessionInfo, len(infos))
	for _, in := range infos {
		now[in.ID] = in
	}
	stale := map[string]bool{}
	for _, it := range items {
		if it.SessionID == "" {
			continue // a mention
		}
		in, ok := now[it.SessionID]
		if !ok {
			stale[it.ID] = true
			continue
		}
		if cur, ok := attention.FromTerminal(terminalOf(in)); !ok || cur.ID != it.ID {
			stale[it.ID] = true
		}
	}
	return stale
}

// terminalOf is what the inbox takes from an agent terminal's listing, but its screen and bubble.
func terminalOf(in *session.SessionInfo) attention.Terminal {
	t := attention.Terminal{
		SessionID:   in.ID,
		SessionName: in.Name,
		BubbleID:    in.BubbleID,
		Agent:       in.Agent,
		State:       in.AgentState,
		Reason:      in.StateReason,
		Tool:        in.AgentTool,
		Dialog:      in.AgentDialog,
		Summary:     in.AgentSummary,
		Detail:      in.StateDetail,
	}
	if in.StateSince != nil {
		t.Since = *in.StateSince
	}
	return t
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
		t := terminalOf(in)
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
