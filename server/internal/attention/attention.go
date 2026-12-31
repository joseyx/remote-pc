// Package attention builds Orbit 2.0's attention inbox (see docs/orbit-2.0/README.md#control-tower):
// one list of everything that waits on the user, most urgent first. Agent terminals enter it by
// their agent state, with the dialog their screen shows when they ask something; ClickUp mentions
// join it from the existing inbox.
package attention

import (
	"fmt"
	"sort"
	"time"

	"orbit/internal/agentstate"
)

// Kinds of inbox item, most urgent first.
const (
	// KindPermission is a CLI dialog that asks to allow a tool call.
	KindPermission = "permission"
	// KindQuestion is the agent asking the user: a question dialog, its report that it is blocked,
	// or an error that ended its turn.
	KindQuestion = "question"
	// KindFinished is an agent whose turn ended: it reported its task done, or waits for what to do
	// next.
	KindFinished = "finished"
	// KindStuck is an agent at work with no progress for a while.
	KindStuck = "stuck"
	// KindMention is a ClickUp comment that mentions the user and waits for an answer.
	KindMention = "mention"
)

// rank orders the kinds; the gap before mentions is where failing CI and review comments go.
var rank = map[string]int{
	KindPermission: 0,
	KindQuestion:   1,
	KindFinished:   2,
	KindStuck:      3,
	KindMention:    5,
}

// TailLines is how many lines of its screen an item without a dialog carries.
const TailLines = 8

// questionTools are the tools with which each agent CLI asks the user a question rather than for
// a permission (the Cockpit's cards word them the same way).
var questionTools = map[string]bool{
	"AskUserQuestion": true, // Claude Code
	"ask_question":    true, // Antigravity CLI
}

// Item is one entry of the inbox.
type Item struct {
	Kind string `json:"kind"`
	// ID names what the user would act on: the terminal in this state since this moment, or the
	// mention. It changes when the terminal moves to another state, even the same one again, so an
	// answer meant for one prompt is never taken for the next.
	ID    string    `json:"id"`
	Since time.Time `json:"since"` // since when it waits

	SessionID   string `json:"sessionId,omitempty"`
	SessionName string `json:"sessionName,omitempty"`
	BubbleID    string `json:"bubbleId,omitempty"`
	BubbleName  string `json:"bubbleName,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	Agent       string `json:"agent,omitempty"`
	State       string `json:"state,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Tool        string `json:"tool,omitempty"`
	Summary     string `json:"summary,omitempty"` // the agent's own line from report_status
	Detail      string `json:"detail,omitempty"`  // the error a turn ended with
	// Prompt is the dialog the terminal shows, for permissions and questions that have one.
	Prompt *Prompt `json:"prompt,omitempty"`
	// Tail is the end of the terminal's screen, for items without a dialog: what the agent last
	// wrote.
	Tail []string `json:"tail,omitempty"`

	Mention any `json:"mention,omitempty"` // the ClickUp mention, for KindMention
}

// Terminal is what the inbox needs to know about one agent terminal.
type Terminal struct {
	SessionID, SessionName string
	BubbleID, BubbleName   string
	Workspace, Agent       string
	State, Reason, Tool    string
	Summary, Detail        string
	Since                  time.Time
	Screen                 []string // the lines the terminal shows
}

// InInbox reports whether an agent terminal in this state and reason waits on the user. Working
// and offline terminals do not, nor one waiting at a fresh session. A turn that ended without hooks
// (ReasonQuiet) stays out too: without hooks every pause in the output looks like that, and only
// the hooks tell a turn's end apart.
func InInbox(state, reason string) bool {
	switch state {
	case agentstate.NeedsYou, agentstate.Done, agentstate.Stuck:
		return true
	case agentstate.Waiting:
		return reason == agentstate.ReasonHookTurnEnded
	}
	return false
}

// FromTerminal returns the inbox item of an agent terminal, or false when it is not in the inbox
// (see InInbox).
func FromTerminal(t Terminal) (Item, bool) {
	if !InInbox(t.State, t.Reason) {
		return Item{}, false
	}
	kind := KindFinished // done, or its turn ended
	switch t.State {
	case agentstate.NeedsYou:
		kind = KindQuestion
		if t.Reason == agentstate.ReasonHookPrompt && !questionTools[t.Tool] {
			kind = KindPermission
		}
	case agentstate.Stuck:
		kind = KindStuck
	}
	it := Item{
		Kind:        kind,
		ID:          fmt.Sprintf("%s@%d", t.SessionID, t.Since.UnixMilli()),
		Since:       t.Since,
		SessionID:   t.SessionID,
		SessionName: t.SessionName,
		BubbleID:    t.BubbleID,
		BubbleName:  t.BubbleName,
		Workspace:   t.Workspace,
		Agent:       t.Agent,
		State:       t.State,
		Reason:      t.Reason,
		Tool:        t.Tool,
		Summary:     t.Summary,
		Detail:      t.Detail,
	}
	if t.Reason == agentstate.ReasonHookPrompt {
		it.Prompt = ParsePrompt(t.Screen)
	}
	if it.Prompt == nil {
		it.Tail = Tail(t.Screen, TailLines)
	}
	return it, true
}

// Sort orders items most urgent first: by kind, then the one waiting longest.
func Sort(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		if ri, rj := rank[items[i].Kind], rank[items[j].Kind]; ri != rj {
			return ri < rj
		}
		if !items[i].Since.Equal(items[j].Since) {
			return items[i].Since.Before(items[j].Since)
		}
		return items[i].ID < items[j].ID
	})
}
