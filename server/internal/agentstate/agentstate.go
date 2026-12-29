// Package agentstate computes the state of each agent terminal for Orbit 2.0 (see
// docs/orbit-2.0/README.md#agent-state-model) from the signals Orbit has about it: the terminal's
// process and output, and the hook events of the agent's CLI.
//
// Signals are ranked: a hook event (an explicit report from the CLI) wins over what the terminal
// output suggests, which is only used when the CLI sends no hooks (Claude Code today, or agy without
// Orbit's hook installed). The one exception combines both: a pending tool call over a terminal
// that went silent is a prompt waiting on the user, since the hooks report no permission requests.
package agentstate

import (
	"sync"
	"time"
)

// The six agent states of Orbit 2.0.
const (
	Working  = "working"   // producing output or running tool calls
	NeedsYou = "needs_you" // waiting on a permission prompt, a question or after an error
	Waiting  = "waiting"   // the turn ended without a question: it waits for new instructions
	Stuck    = "stuck"     // working, but without progress for Config.StuckAfter
	Done     = "done"      // reported finished (set by report_status, a later step)
	Offline  = "offline"   // no agent process: the terminal exited
)

// Hook states of an agent conversation, as its CLI's hooks report them.
const (
	HookRunning     = "running"      // a turn is in progress
	HookToolPending = "tool_pending" // a tool call started and has not finished: running, or waiting on a permission prompt
	HookPrompt      = "prompt"       // the CLI said it shows a permission prompt (Claude Code's Notification hook)
	HookTurnEnded   = "turn_ended"   // the execution loop stopped; the agent waits for the user
)

// Reasons name the signal that decided a state; the Cockpit words them for each card.
const (
	ReasonExited        = "exited"          // the terminal's process exited
	ReasonHookRunning   = "hook_running"    // a turn is in progress, between tool calls
	ReasonHookTool      = "hook_tool"       // a tool call is in progress (Result.Tool names it)
	ReasonHookPrompt    = "hook_prompt"     // a tool call waits on the user: a permission prompt or a question (Result.Tool names it)
	ReasonHookTurnEnded = "hook_turn_ended" // the turn ended normally
	ReasonHookError     = "hook_error"      // the turn ended with an error (Result.Detail holds it)
	ReasonNoProgress    = "no_progress"     // a turn is in progress but no hook event came for StuckAfter
	ReasonOutput        = "output"          // recent terminal output (no hook events)
	ReasonQuiet         = "quiet"           // no recent terminal output (no hook events)
)

// Config holds the thresholds of the state model.
type Config struct {
	// WorkingWindow is how recent terminal output must be to count as working. A pending tool call
	// whose terminal stays silent for longer waits on a prompt.
	WorkingWindow time.Duration
	// StuckAfter is how long a turn may go without a hook event before it counts as stuck.
	StuckAfter time.Duration
	// PromptSettle is how long after a reported prompt its dialog may still be drawing: output
	// after that means the user answered it. It covers the hook's report to the daemon (at most
	// 1.5 s), which the CLI may wait for before it draws the dialog.
	PromptSettle time.Duration
}

// DefaultConfig matches the design doc: output in the last few seconds means working, and 15
// minutes without progress means stuck.
var DefaultConfig = Config{WorkingWindow: 4 * time.Second, StuckAfter: 15 * time.Minute, PromptSettle: 2500 * time.Millisecond}

// Hook is the latest hook-reported state of the conversation running in a terminal.
type Hook struct {
	State string
	Tool  string // the tool of a pending call
	Error string // the error the turn ended with
	// TurnStartedAt is when the current (or last) turn started.
	TurnStartedAt time.Time
	// PromptAt is when the prompt of HookPrompt opened; when zero, UpdatedAt stands in.
	PromptAt time.Time
	// UpdatedAt is when the last hook event happened.
	UpdatedAt time.Time
}

// Signals is what Orbit knows about one agent terminal.
type Signals struct {
	Running    bool      // the terminal's process is alive
	LastOutput time.Time // last PTY output; zero if none
	Hook       *Hook     // nil when the CLI sent no hook events for this terminal
}

// Result is the computed state of one agent terminal.
type Result struct {
	State  string
	Reason string
	Tool   string // the tool in use, for ReasonHookTool, ReasonHookPrompt and ReasonNoProgress
	Detail string // the error text, for ReasonHookError
	// Since is when the signals put the start of this state; zero when they cannot tell (the
	// Tracker then keeps the time it first saw the state).
	Since time.Time
}

// Compute returns the state the signals point to at now.
func Compute(sig Signals, now time.Time, cfg Config) Result {
	if !sig.Running {
		return Result{State: Offline, Reason: ReasonExited}
	}
	if h := sig.Hook; h != nil {
		if h.State == HookTurnEnded {
			if h.Error != "" {
				return Result{State: NeedsYou, Reason: ReasonHookError, Detail: h.Error, Since: h.UpdatedAt}
			}
			return Result{State: Waiting, Reason: ReasonHookTurnEnded, Since: h.UpdatedAt}
		}
		state := h.State
		if state == HookPrompt {
			// The CLI itself reported the prompt: no need to wait for its terminal to go silent.
			// Claude Code reports no answer, only the tool's end, so output resumed after the dialog
			// was drawn means the user answered it: the tool call is running (Claude Code 2.1.358
			// draws the dialog as the hook runs, then stays silent until a key is pressed; its spinner
			// redraws about every 0.1 s while an approved command runs).
			promptAt := h.PromptAt
			if promptAt.IsZero() {
				promptAt = h.UpdatedAt
			}
			if !answered(sig, promptAt, now, cfg) {
				since := promptAt
				if sig.LastOutput.Sub(promptAt) > cfg.PromptSettle {
					since = sig.LastOutput // answered, then silent again: waiting since the output stopped
				}
				return Result{State: NeedsYou, Reason: ReasonHookPrompt, Tool: h.Tool, Since: since}
			}
			state = HookToolPending
		}
		if state == HookToolPending && quiet(sig, now, cfg) {
			// An agent at work never leaves its terminal at rest: agy's spinner redraws about every
			// 0.1 s while it thinks and while a command runs. At a permission prompt or a question
			// the terminal goes silent with the tool call still pending (Antigravity CLI 1.6.5).
			// Checked before Stuck: a prompt waits as long as the user takes.
			since := sig.LastOutput
			if since.Before(h.UpdatedAt) {
				since = h.UpdatedAt
			}
			return Result{State: NeedsYou, Reason: ReasonHookPrompt, Tool: h.Tool, Since: since}
		}
		tool := ""
		if state == HookToolPending {
			tool = h.Tool
		}
		if cfg.StuckAfter > 0 && !h.UpdatedAt.IsZero() && now.Sub(h.UpdatedAt) >= cfg.StuckAfter {
			return Result{State: Stuck, Reason: ReasonNoProgress, Tool: tool, Since: h.UpdatedAt.Add(cfg.StuckAfter)}
		}
		since := h.TurnStartedAt
		if since.IsZero() {
			since = h.UpdatedAt
		}
		if tool != "" {
			return Result{State: Working, Reason: ReasonHookTool, Tool: tool, Since: since}
		}
		return Result{State: Working, Reason: ReasonHookRunning, Since: since}
	}
	if !sig.LastOutput.IsZero() && now.Sub(sig.LastOutput) <= cfg.WorkingWindow {
		return Result{State: Working, Reason: ReasonOutput}
	}
	r := Result{State: Waiting, Reason: ReasonQuiet}
	if !sig.LastOutput.IsZero() {
		r.Since = sig.LastOutput.Add(cfg.WorkingWindow)
	}
	return r
}

// quiet reports whether the terminal has been silent for longer than the working window. A
// terminal that never wrote anything tells nothing, so it is not quiet.
func quiet(sig Signals, now time.Time, cfg Config) bool {
	return !sig.LastOutput.IsZero() && now.Sub(sig.LastOutput) > cfg.WorkingWindow
}

// answered reports whether the terminal is writing again since a reported prompt: recent output
// that came more than PromptSettle after the prompt, so it is not the dialog being drawn.
func answered(sig Signals, promptAt, now time.Time, cfg Config) bool {
	return !sig.LastOutput.IsZero() && now.Sub(sig.LastOutput) <= cfg.WorkingWindow &&
		sig.LastOutput.Sub(promptAt) > cfg.PromptSettle
}

// Tracker remembers since when each terminal has been in its state, for the states whose signals
// cannot tell (working from terminal output, offline). It is safe for concurrent use.
type Tracker struct {
	mu   sync.Mutex
	last map[string]tracked
}

type tracked struct {
	state string
	since time.Time
}

// NewTracker returns an empty Tracker.
func NewTracker() *Tracker {
	return &Tracker{last: make(map[string]tracked)}
}

// Observe records r for the terminal key and returns since when it has been in r's state: the
// signals' own Since when they have one (never later than now), else the time this Tracker first
// saw the state.
func (t *Tracker) Observe(key string, r Result, now time.Time) time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	since := r.Since
	if since.After(now) {
		since = now
	}
	if since.IsZero() {
		if prev, ok := t.last[key]; ok && prev.state == r.State {
			since = prev.since
		} else {
			since = now
		}
	}
	t.last[key] = tracked{state: r.State, since: since}
	return since
}

// Retain forgets every terminal not in keep, such as closed ones.
func (t *Tracker) Retain(keep map[string]bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k := range t.last {
		if !keep[k] {
			delete(t.last, k)
		}
	}
}
