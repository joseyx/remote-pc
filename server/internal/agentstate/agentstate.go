// Package agentstate computes the state of each agent terminal for Orbit 2.0 (see
// docs/orbit-2.0/README.md#agent-state-model) from the signals Orbit has about it: the terminal's
// process and output, the hook events of the agent's CLI, and the agent's own report_status.
//
// Signals are ranked: a hook event (an explicit report from the CLI) wins over what the terminal
// output suggests, which is only used when the CLI sends no hooks (a CLI without Orbit's hook
// installed). The agent's report adds what neither can tell: that its task is done, or that it is
// blocked on the user, once its turn ends. Two rules combine hooks and output: a pending tool call
// over a terminal that went silent is a prompt waiting on the user (agy reports no permission
// requests), and output resumed after a reported prompt means the user answered it. A turn that
// ended with background tasks still running (agy's Stop with fullyIdle false) is still work: the
// agent resumes on its own when they finish.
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
	Done     = "done"      // the agent reported its task finished, and its turn ended
	Offline  = "offline"   // no agent process: the terminal exited
)

// Hook states of an agent conversation, as its CLI's hooks report them.
const (
	HookRunning     = "running"      // a turn is in progress
	HookToolPending = "tool_pending" // a tool call started and has not finished: running, or waiting on a permission prompt
	HookPrompt      = "prompt"       // the CLI said it shows a permission prompt (Claude Code's Notification hook)
	HookTurnEnded   = "turn_ended"   // the execution loop stopped; the agent waits for the user
)

// States an agent reports with report_status.
const (
	ReportWorking = "working" // it started or is making progress
	ReportBlocked = "blocked" // it needs a decision or help from the user to go on
	ReportDone    = "done"    // it finished its task
)

// Reasons name the signal that decided a state; the Cockpit words them for each card.
const (
	ReasonExited           = "exited"             // the terminal's process exited
	ReasonHookRunning      = "hook_running"       // a turn is in progress, between tool calls
	ReasonHookTool         = "hook_tool"          // a tool call is in progress (Result.Tool names it)
	ReasonHookPrompt       = "hook_prompt"        // a tool call waits on the user: a permission prompt or a question (Result.Tool names it)
	ReasonHookTurnEnded    = "hook_turn_ended"    // the turn ended normally
	ReasonHookSessionStart = "hook_session_start" // the CLI started, resumed or cleared its session: it waits at a fresh prompt and no turn ran
	ReasonHookError        = "hook_error"         // the turn ended with an error (Result.Detail holds it)
	ReasonHookBackground   = "hook_background"    // the turn ended while a background task it started still runs
	ReasonNoProgress       = "no_progress"        // a turn is in progress but no hook event came for StuckAfter
	ReasonOutput           = "output"             // recent terminal output (no hook events)
	ReasonQuiet            = "quiet"              // no recent terminal output (no hook events)
	ReasonReportDone       = "report_done"        // the agent reported its task done (Result.Summary says what)
	ReasonReportBlocked    = "report_blocked"     // the agent reported it needs the user (Result.Summary says why)
)

// Dialogs an agent can wait at, for ReasonHookPrompt (Result.Dialog).
const (
	DialogPermission = "permission" // it asks to run a tool
	DialogQuestion   = "question"   // it asks the user something: with a question tool, or for an MCP server
)

// questionTools are the tools with which each agent CLI asks the user a question rather than for
// permission to act.
var questionTools = map[string]bool{
	"AskUserQuestion": true, // Claude Code
	"ask_question":    true, // Antigravity CLI
}

// dialog is the dialog of the prompt h waits at: a question when the CLI said so, or when the
// pending tool is how the CLI asks; a permission otherwise.
func dialog(h *Hook) string {
	if h.Question || questionTools[h.Tool] {
		return DialogQuestion
	}
	return DialogPermission
}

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
	// ReportOutputGrace is, for a CLI without hooks, how long the terminal may keep writing after a
	// report before the report stops counting: without hooks Orbit cannot see a new turn start, and
	// an agent writes its last message right after reporting.
	ReportOutputGrace time.Duration
}

// DefaultConfig matches the design doc: output in the last few seconds means working, and 15
// minutes without progress means stuck.
var DefaultConfig = Config{
	WorkingWindow:     4 * time.Second,
	StuckAfter:        15 * time.Minute,
	PromptSettle:      2500 * time.Millisecond,
	ReportOutputGrace: time.Minute,
}

// Hook is the latest hook-reported state of the conversation running in a terminal.
type Hook struct {
	State string
	Tool  string // the tool of a pending call
	Error string // the error the turn ended with
	// TurnStartedAt is when the current (or last) turn started.
	TurnStartedAt time.Time
	// PromptAt is when the prompt of HookPrompt opened; when zero, UpdatedAt stands in.
	PromptAt time.Time
	// Question is set when the CLI said the prompt of HookPrompt asks the user a question, not for
	// permission: Claude Code's elicitation dialog, an MCP server asking for input, names no tool.
	Question bool
	// Background is set when the turn ended (HookTurnEnded) with background tasks of the agent still
	// running, such as a command agy moved to the background after its WaitMsBeforeAsync. agy 1.6.5
	// sends PostToolUse for such a command when it finishes and then resumes on its own, so the agent
	// is not waiting for the user. A command it started as a daemon, such as a dev server, does not
	// count: agy reports the turn fully idle while that keeps running.
	Background bool
	// SessionStart is set when the turn counts as ended because the CLI started, resumed or cleared
	// its session (Claude Code's SessionStart), not because a turn ran: the agent waits at a fresh
	// prompt. The phone alerts when a turn ends, so it must tell the two apart.
	SessionStart bool
	// UpdatedAt is when the last hook event happened.
	UpdatedAt time.Time
}

// Report is the agent's latest report_status for its terminal.
type Report struct {
	State   string // ReportWorking, ReportBlocked or ReportDone
	Summary string // one line on what the agent does, needs or finished
	At      time.Time
}

// Signals is what Orbit knows about one agent terminal.
type Signals struct {
	Running    bool      // the terminal's process is alive
	LastOutput time.Time // last PTY output; zero if none
	Hook       *Hook     // nil when the CLI sent no hook events for this terminal
	Report     *Report   // nil when the agent never called report_status from this terminal
}

// Result is the computed state of one agent terminal.
type Result struct {
	State  string
	Reason string
	Tool   string // the tool in use, for ReasonHookTool, ReasonHookPrompt and ReasonNoProgress
	Dialog string // DialogPermission or DialogQuestion, for ReasonHookPrompt
	Detail string // the error text, for ReasonHookError
	// Summary is the agent's own line from its report, while the report still describes its work.
	Summary string
	// Since is when the signals put the start of this state; zero when they cannot tell (the
	// Tracker then keeps the time it first saw the state).
	Since time.Time
}

// Compute returns the state the signals point to at now.
func Compute(sig Signals, now time.Time, cfg Config) Result {
	if !sig.Running {
		return Result{State: Offline, Reason: ReasonExited}
	}
	rep := currentReport(sig, cfg)
	r := compute(sig, rep, now, cfg)
	if rep != nil {
		r.Summary = rep.Summary
	}
	return r
}

func compute(sig Signals, rep *Report, now time.Time, cfg Config) Result {
	if h := sig.Hook; h != nil {
		if h.State == HookTurnEnded {
			if h.Error != "" {
				return Result{State: NeedsYou, Reason: ReasonHookError, Detail: h.Error, Since: h.UpdatedAt}
			}
			if r, ok := reported(rep, later(h.UpdatedAt, rep)); ok {
				return r // the turn ended on the agent's own report: done, or blocked on the user
			}
			if h.Background {
				// Its terminal stays silent meanwhile (agy draws the task as running and redraws
				// nothing), so only the hook can tell; a task that runs for StuckAfter makes it stuck.
				progress := later(h.UpdatedAt, rep)
				if cfg.StuckAfter > 0 && now.Sub(progress) >= cfg.StuckAfter {
					return Result{State: Stuck, Reason: ReasonNoProgress, Since: progress.Add(cfg.StuckAfter)}
				}
				since := h.TurnStartedAt
				if since.IsZero() {
					since = h.UpdatedAt
				}
				return Result{State: Working, Reason: ReasonHookBackground, Since: since}
			}
			reason := ReasonHookTurnEnded
			if h.SessionStart {
				reason = ReasonHookSessionStart
			}
			return Result{State: Waiting, Reason: reason, Since: h.UpdatedAt}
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
				return Result{State: NeedsYou, Reason: ReasonHookPrompt, Tool: h.Tool, Dialog: dialog(h), Since: since}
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
			return Result{State: NeedsYou, Reason: ReasonHookPrompt, Tool: h.Tool, Dialog: dialog(h), Since: since}
		}
		tool := ""
		if state == HookToolPending {
			tool = h.Tool
		}
		progress := later(h.UpdatedAt, rep) // a report is progress too
		if cfg.StuckAfter > 0 && !progress.IsZero() && now.Sub(progress) >= cfg.StuckAfter {
			return Result{State: Stuck, Reason: ReasonNoProgress, Tool: tool, Since: progress.Add(cfg.StuckAfter)}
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
	var quietSince time.Time
	if !sig.LastOutput.IsZero() {
		quietSince = sig.LastOutput.Add(cfg.WorkingWindow)
	}
	if r, ok := reported(rep, later(quietSince, rep)); ok {
		return r
	}
	return Result{State: Waiting, Reason: ReasonQuiet, Since: quietSince}
}

// currentReport is the agent's report while it still describes its work. With hooks, that is a
// report made in the current turn (or the last one, once it ended): a new turn starts without one.
// Without hooks, it is a report the terminal did not keep writing long after.
func currentReport(sig Signals, cfg Config) *Report {
	rep := sig.Report
	if rep == nil || rep.State == "" {
		return nil
	}
	if h := sig.Hook; h != nil {
		start := h.TurnStartedAt
		if start.IsZero() {
			start = h.UpdatedAt // no turn yet (a session that only started): older reports are stale
		}
		if rep.At.Before(start) {
			return nil
		}
		return rep
	}
	if sig.LastOutput.Sub(rep.At) > cfg.ReportOutputGrace {
		return nil
	}
	return rep
}

// reported is the state an idle agent's report gives: Done for done, Needs you for blocked. A
// working report changes nothing on an idle terminal.
func reported(rep *Report, since time.Time) (Result, bool) {
	if rep == nil {
		return Result{}, false
	}
	switch rep.State {
	case ReportDone:
		return Result{State: Done, Reason: ReasonReportDone, Since: since}, true
	case ReportBlocked:
		return Result{State: NeedsYou, Reason: ReasonReportBlocked, Since: since}, true
	}
	return Result{}, false
}

// later is the later of t and the report's time.
func later(t time.Time, rep *Report) time.Time {
	if rep != nil && rep.At.After(t) {
		return rep.At
	}
	return t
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
