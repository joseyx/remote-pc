package agentstate

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

func TestCompute(t *testing.T) {
	cfg := DefaultConfig
	now := t0.Add(time.Hour)
	turn := now.Add(-3 * time.Minute)
	cases := []struct {
		name string
		sig  Signals
		want Result
	}{
		{
			name: "exited terminal is offline even with a running hook",
			sig:  Signals{Running: false, Hook: &Hook{State: HookRunning, UpdatedAt: now}},
			want: Result{State: Offline, Reason: ReasonExited},
		},
		{
			name: "tool call in progress",
			sig:  Signals{Running: true, Hook: &Hook{State: HookToolPending, Tool: "run_command", TurnStartedAt: turn, UpdatedAt: now.Add(-time.Second)}},
			want: Result{State: Working, Reason: ReasonHookTool, Tool: "run_command", Since: turn},
		},
		{
			name: "between tool calls",
			sig:  Signals{Running: true, Hook: &Hook{State: HookRunning, Tool: "stale", TurnStartedAt: turn, UpdatedAt: now.Add(-time.Second)}},
			want: Result{State: Working, Reason: ReasonHookRunning, Since: turn},
		},
		{
			name: "turn start unknown falls back to the last event",
			sig:  Signals{Running: true, Hook: &Hook{State: HookRunning, UpdatedAt: now.Add(-time.Second)}},
			want: Result{State: Working, Reason: ReasonHookRunning, Since: now.Add(-time.Second)},
		},
		{
			name: "turn ended",
			sig:  Signals{Running: true, Hook: &Hook{State: HookTurnEnded, TurnStartedAt: turn, UpdatedAt: now.Add(-time.Minute)}},
			want: Result{State: Waiting, Reason: ReasonHookTurnEnded, Since: now.Add(-time.Minute)},
		},
		{
			name: "turn ended with an error needs you",
			sig:  Signals{Running: true, Hook: &Hook{State: HookTurnEnded, Error: "quota exceeded", UpdatedAt: now.Add(-time.Minute)}},
			want: Result{State: NeedsYou, Reason: ReasonHookError, Detail: "quota exceeded", Since: now.Add(-time.Minute)},
		},
		{
			name: "the hook wins over quiet terminal output",
			sig:  Signals{Running: true, LastOutput: now.Add(-time.Minute), Hook: &Hook{State: HookRunning, UpdatedAt: now.Add(-time.Minute)}},
			want: Result{State: Working, Reason: ReasonHookRunning, Since: now.Add(-time.Minute)},
		},
		{
			name: "a tool call over a writing terminal is working",
			sig:  Signals{Running: true, LastOutput: now.Add(-cfg.WorkingWindow), Hook: &Hook{State: HookToolPending, Tool: "run_command", TurnStartedAt: turn, UpdatedAt: now.Add(-time.Minute)}},
			want: Result{State: Working, Reason: ReasonHookTool, Tool: "run_command", Since: turn},
		},
		{
			name: "a tool call over a silent terminal waits on a prompt since the output stopped",
			sig:  Signals{Running: true, LastOutput: now.Add(-5 * time.Second), Hook: &Hook{State: HookToolPending, Tool: "run_command", TurnStartedAt: turn, UpdatedAt: now.Add(-6 * time.Second)}},
			want: Result{State: NeedsYou, Reason: ReasonHookPrompt, Tool: "run_command", Since: now.Add(-5 * time.Second)},
		},
		{
			name: "a prompt never shown after the tool started counts from the tool call",
			sig:  Signals{Running: true, LastOutput: now.Add(-time.Minute), Hook: &Hook{State: HookToolPending, Tool: "read_file", UpdatedAt: now.Add(-30 * time.Second)}},
			want: Result{State: NeedsYou, Reason: ReasonHookPrompt, Tool: "read_file", Since: now.Add(-30 * time.Second)},
		},
		{
			name: "a prompt left unanswered past StuckAfter still needs you",
			sig:  Signals{Running: true, LastOutput: now.Add(-cfg.StuckAfter - time.Minute), Hook: &Hook{State: HookToolPending, Tool: "run_command", UpdatedAt: now.Add(-cfg.StuckAfter - time.Minute)}},
			want: Result{State: NeedsYou, Reason: ReasonHookPrompt, Tool: "run_command", Since: now.Add(-cfg.StuckAfter - time.Minute)},
		},
		{
			name: "a prompt the CLI reports needs you at once, even over a writing terminal",
			sig:  Signals{Running: true, LastOutput: now, Hook: &Hook{State: HookPrompt, Tool: "Bash", TurnStartedAt: turn, UpdatedAt: now.Add(-2 * time.Second)}},
			want: Result{State: NeedsYou, Reason: ReasonHookPrompt, Tool: "Bash", Since: now.Add(-2 * time.Second)},
		},
		{
			name: "output resumed well after a reported prompt means it was answered: the tool runs",
			sig:  Signals{Running: true, LastOutput: now, Hook: &Hook{State: HookPrompt, Tool: "Bash", TurnStartedAt: turn, UpdatedAt: now.Add(-10 * time.Second)}},
			want: Result{State: Working, Reason: ReasonHookTool, Tool: "Bash", Since: turn},
		},
		{
			name: "an answered prompt whose terminal goes silent again needs you",
			sig:  Signals{Running: true, LastOutput: now.Add(-5 * time.Second), Hook: &Hook{State: HookPrompt, Tool: "Bash", TurnStartedAt: turn, UpdatedAt: now.Add(-20 * time.Second)}},
			want: Result{State: NeedsYou, Reason: ReasonHookPrompt, Tool: "Bash", Since: now.Add(-5 * time.Second)},
		},
		{
			name: "an answered prompt still counts as stuck after StuckAfter without events",
			sig:  Signals{Running: true, LastOutput: now, Hook: &Hook{State: HookPrompt, Tool: "Bash", TurnStartedAt: turn, UpdatedAt: now.Add(-cfg.StuckAfter)}},
			want: Result{State: Stuck, Reason: ReasonNoProgress, Tool: "Bash", Since: now},
		},
		{
			name: "a prompt counts from when it opened, not from a later event of a parallel tool",
			sig:  Signals{Running: true, Hook: &Hook{State: HookPrompt, Tool: "Bash", PromptAt: now.Add(-30 * time.Second), UpdatedAt: now.Add(-5 * time.Second)}},
			want: Result{State: NeedsYou, Reason: ReasonHookPrompt, Tool: "Bash", Since: now.Add(-30 * time.Second)},
		},
		{
			name: "output long after the prompt opened answers it, even right after a parallel tool's event",
			sig:  Signals{Running: true, LastOutput: now, Hook: &Hook{State: HookPrompt, Tool: "Bash", TurnStartedAt: turn, PromptAt: now.Add(-10 * time.Second), UpdatedAt: now.Add(-time.Second)}},
			want: Result{State: Working, Reason: ReasonHookTool, Tool: "Bash", Since: turn},
		},
		{
			name: "a reported prompt left past StuckAfter still needs you",
			sig:  Signals{Running: true, Hook: &Hook{State: HookPrompt, Tool: "Bash", UpdatedAt: now.Add(-cfg.StuckAfter - time.Minute)}},
			want: Result{State: NeedsYou, Reason: ReasonHookPrompt, Tool: "Bash", Since: now.Add(-cfg.StuckAfter - time.Minute)},
		},
		{
			name: "a tool call with no output yet is not a prompt",
			sig:  Signals{Running: true, Hook: &Hook{State: HookToolPending, Tool: "run_command", TurnStartedAt: turn, UpdatedAt: now.Add(-time.Minute)}},
			want: Result{State: Working, Reason: ReasonHookTool, Tool: "run_command", Since: turn},
		},
		{
			name: "the hook wins over fresh terminal output",
			sig:  Signals{Running: true, LastOutput: now, Hook: &Hook{State: HookTurnEnded, UpdatedAt: now.Add(-time.Minute)}},
			want: Result{State: Waiting, Reason: ReasonHookTurnEnded, Since: now.Add(-time.Minute)},
		},
		{
			name: "no hook event for StuckAfter is stuck",
			sig:  Signals{Running: true, Hook: &Hook{State: HookToolPending, Tool: "run_command", TurnStartedAt: turn.Add(-time.Hour), UpdatedAt: now.Add(-cfg.StuckAfter)}},
			want: Result{State: Stuck, Reason: ReasonNoProgress, Tool: "run_command", Since: now},
		},
		{
			name: "just under StuckAfter still works",
			sig:  Signals{Running: true, Hook: &Hook{State: HookRunning, TurnStartedAt: turn, UpdatedAt: now.Add(-cfg.StuckAfter + time.Second)}},
			want: Result{State: Working, Reason: ReasonHookRunning, Since: turn},
		},
		{
			name: "a long wait after the turn ended is not stuck",
			sig:  Signals{Running: true, Hook: &Hook{State: HookTurnEnded, UpdatedAt: now.Add(-2 * time.Hour)}},
			want: Result{State: Waiting, Reason: ReasonHookTurnEnded, Since: now.Add(-2 * time.Hour)},
		},
		{
			name: "no hook: recent output is working",
			sig:  Signals{Running: true, LastOutput: now.Add(-cfg.WorkingWindow)},
			want: Result{State: Working, Reason: ReasonOutput},
		},
		{
			name: "no hook: quiet output is waiting since the window ran out",
			sig:  Signals{Running: true, LastOutput: now.Add(-time.Minute)},
			want: Result{State: Waiting, Reason: ReasonQuiet, Since: now.Add(-time.Minute + cfg.WorkingWindow)},
		},
		{
			name: "no hook and no output yet",
			sig:  Signals{Running: true},
			want: Result{State: Waiting, Reason: ReasonQuiet},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Compute(tc.sig, now, cfg); got != tc.want {
				t.Errorf("Compute() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestTracker_UsesTheSignalsSinceWhenKnown(t *testing.T) {
	tr := NewTracker()
	turn := t0.Add(-time.Minute)
	if got := tr.Observe("a", Result{State: Working, Since: turn}, t0); !got.Equal(turn) {
		t.Fatalf("since = %v, want %v", got, turn)
	}
	// A since in the future (clock skew in a hook event) is clamped to now.
	if got := tr.Observe("a", Result{State: Waiting, Since: t0.Add(time.Hour)}, t0); !got.Equal(t0) {
		t.Fatalf("future since = %v, want %v", got, t0)
	}
}

func TestTracker_KeepsTheFirstSightingOfAStateWithoutSince(t *testing.T) {
	tr := NewTracker()
	if got := tr.Observe("a", Result{State: Working}, t0); !got.Equal(t0) {
		t.Fatalf("first sighting = %v, want %v", got, t0)
	}
	later := t0.Add(30 * time.Second)
	if got := tr.Observe("a", Result{State: Working}, later); !got.Equal(t0) {
		t.Fatalf("same state later = %v, want the first sighting %v", got, t0)
	}
	// Another state starts its own clock.
	if got := tr.Observe("a", Result{State: Offline}, later); !got.Equal(later) {
		t.Fatalf("new state = %v, want %v", got, later)
	}
	// Terminals are tracked apart.
	if got := tr.Observe("b", Result{State: Working}, later); !got.Equal(later) {
		t.Fatalf("other terminal = %v, want %v", got, later)
	}
}

func TestTracker_RetainForgetsClosedTerminals(t *testing.T) {
	tr := NewTracker()
	tr.Observe("a", Result{State: Working}, t0)
	tr.Observe("b", Result{State: Working}, t0)
	tr.Retain(map[string]bool{"b": true})
	later := t0.Add(time.Minute)
	if got := tr.Observe("a", Result{State: Working}, later); !got.Equal(later) {
		t.Fatalf("forgotten terminal = %v, want a fresh %v", got, later)
	}
	if got := tr.Observe("b", Result{State: Working}, later); !got.Equal(t0) {
		t.Fatalf("kept terminal = %v, want %v", got, t0)
	}
}
