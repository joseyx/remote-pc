package attention

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"orbit/internal/agentstate"
	"orbit/internal/vtscreen"
)

// screenOf renders the first upto bytes of a real agent's output, captured through ConPTY, as the
// session's screen shows it (see vtscreen/testdata).
func screenOf(t *testing.T, fixture string, cols, rows, upto int) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "vtscreen", "testdata", fixture))
	if err != nil {
		t.Fatal(err)
	}
	if upto > 0 {
		data = data[:upto]
	}
	s := vtscreen.New(cols, rows)
	s.Write(data)
	return s.Lines()
}

// Byte offsets into the Claude Code capture.
const (
	claudeAtPermission = 4273  // the Bash tool's permission prompt is open
	claudeTurnEnded    = 14171 // the command ran and the turn ended
)

func TestParsePrompt_AgyPermission(t *testing.T) {
	p := ParsePrompt(screenOf(t, "agy-permission.bin", 120, 32, 0))
	want := &Prompt{
		Text: []string{"Requesting permission for:", "echo orbit-prompt-test", "Run this command?"},
		Options: []Option{
			{Number: 1, Label: "Yes, run command", Selected: true},
			{Number: 2, Label: "Yes, and always allow in this conversation for commands that start with 'echo orbit-prompt-test'"},
			{Number: 3, Label: "Yes, and always allow for commands that start with 'echo orbit-prompt-test' (Persist to settings.json)"},
			{Number: 4, Label: "No, cancel"},
		},
		Hint: "↑/↓ Navigate · tab Amend · ctrl+g edit/expand command",
	}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("ParsePrompt =\n%+v\nwant\n%+v", p, want)
	}
}

func TestParsePrompt_ClaudePermission(t *testing.T) {
	p := ParsePrompt(screenOf(t, "claude-prompts.bin", 120, 34, claudeAtPermission))
	want := &Prompt{
		Text: []string{
			"Bash command",
			"Print 9 after a 20-second delay",
			`node -e "setTimeout(()=>console.log(9),20000)"`,
			"Do you want to proceed?",
		},
		Options: []Option{
			{Number: 1, Label: "Yes", Selected: true},
			{Number: 2, Label: "Yes, and don’t ask again for: node *"},
			{Number: 3, Label: "Yes, and switch to auto mode · auto mode handles these prompts for you"},
			{Number: 4, Label: "No"},
		},
		Hint: "tab to amend · ctrl+x r to report unwanted prompt · esc to cancel",
	}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("ParsePrompt =\n%+v\nwant\n%+v", p, want)
	}
}

func TestParsePrompt_ClaudeQuestion(t *testing.T) {
	p := ParsePrompt(screenOf(t, "claude-prompts.bin", 120, 34, 0))
	want := &Prompt{
		Text: []string{"Ask · Drink", "Tea or coffee?"},
		Options: []Option{
			{Number: 1, Label: "Tea", Detail: "You prefer tea.", Selected: true},
			{Number: 2, Label: "Coffee", Detail: "You prefer coffee."},
			{Number: 3, Label: "Type something else"},
		},
		Hint: "↑/↓ to navigate · enter to select · esc to cancel",
	}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("ParsePrompt =\n%+v\nwant\n%+v", p, want)
	}
}

func TestParsePrompt_NoDialog(t *testing.T) {
	cases := map[string][]string{
		"a turn that ended": screenOf(t, "claude-prompts.bin", 120, 34, claudeTurnEnded),
		"agy at work":       screenOf(t, "agy-permission.bin", 120, 32, 7785),
		"an empty screen":   nil,
		// An agent's own numbered list has no cursor on any option.
		"a list in the output": {"Plan:", "1. Read the file", "2. Fix the bug", "3. Run the tests", "", "> "},
		// A dialog further up than the CLI draws one is an old one scrolled away.
		"an old dialog": {"Do you want to proceed?", "> 1. Yes", "  2. No", "", "one", "two", "three", "four", "five"},
		// Two selected options are not a dialog either.
		"two cursors": {"Pick", "> 1. A", "> 2. B"},
	}
	for name, lines := range cases {
		if p := ParsePrompt(lines); p != nil {
			t.Errorf("%s: ParsePrompt = %+v, want nil", name, p)
		}
	}
}

func TestParsePrompt_TakesTheLowestDialog(t *testing.T) {
	lines := []string{
		"> 1. old", "  2. older", "",
		"────────────────────",
		"Allow this?",
		"❯ 1. Allow",
		"  2. Deny",
	}
	p := ParsePrompt(lines)
	if p == nil || p.Options[0].Label != "Allow" || !reflect.DeepEqual(p.Text, []string{"Allow this?"}) {
		t.Errorf("ParsePrompt = %+v, want the dialog at the bottom", p)
	}
}

func TestTail_LeavesOutTheInputBoxAndStatus(t *testing.T) {
	got := Tail(screenOf(t, "claude-prompts.bin", 120, 34, claudeTurnEnded), 3)
	want := []string{
		"  ⎿ \u00a09", // Claude Code puts a no-break space after the elbow
		"● The command ran and printed 9 after its 20-second delay. I ran it exactly as you wrote it, so the delay stayed in.",
		"✻ Baked for 22s · done 1:34 PM",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Tail =\n%q\nwant\n%q", got, want)
	}
	// A plain shell has no input box: its last lines are the end of the screen.
	if got := Tail([]string{"PS C:\\repo> git status", "nothing to commit", "PS C:\\repo>", "", ""}, 2); !reflect.DeepEqual(got, []string{"nothing to commit", "PS C:\\repo>"}) {
		t.Errorf("shell Tail = %q", got)
	}
}

// Only an input box at the bottom is cut: a rule and a quote in the output are output.
func TestTail_KeepsOutputThatLooksLikeAnInputBox(t *testing.T) {
	rule := strings.Repeat("─", 40)
	cases := []struct {
		name  string
		lines []string
		want  []string
	}{
		{"a quote after a rule", []string{"antes", "--------------------", "> cita", "resultado final", ""}, []string{"antes", "> cita", "resultado final"}},
		{"a quote between rules, far from the bottom", []string{"a", rule, "> cita", rule, "1", "2", "3", "4", "5", ""}, []string{"a", "> cita", "1", "2", "3", "4", "5"}},
		{"a box that is not closed", []string{"a", rule, "> escribe", ""}, []string{"a", "> escribe"}},
		{"the box, with its status lines", []string{"a", rule, "> escribe", rule, "  estado", "  ⏵⏵ auto mode on", "", ""}, []string{"a"}},
		{"the box, input wrapped to more lines", []string{"a", rule, "> una línea", "  y otra", rule, "  estado"}, []string{"a"}},
		{"the box, under a quote between rules", []string{"a", rule, "> cita", rule, "b", rule, "❯ ", rule, "  estado"}, []string{"a", "> cita", "b"}},
		{"two rules with no prompt between", []string{"a", rule, "texto", rule, ""}, []string{"a", "texto"}},
		{"a quote between rules, then text and a rule", []string{"a", rule, "> cita", rule, "b", rule, ""}, []string{"a", "> cita", "b"}},
	}
	for _, c := range cases {
		if got := Tail(c.lines, 10); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: Tail = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestFromTerminal_KindsByState(t *testing.T) {
	since := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	permission := screenOf(t, "claude-prompts.bin", 120, 34, claudeAtPermission)
	question := screenOf(t, "claude-prompts.bin", 120, 34, 0)
	cases := []struct {
		name, state, reason, tool string
		dialog                    string // agentstate's, at a prompt
		screen                    []string
		kind                      string // "" when it stays out of the inbox
		withPrompt                bool
	}{
		{"claude permission", agentstate.NeedsYou, agentstate.ReasonHookPrompt, "Bash", agentstate.DialogPermission, permission, KindPermission, true},
		{"claude question", agentstate.NeedsYou, agentstate.ReasonHookPrompt, "AskUserQuestion", agentstate.DialogQuestion, question, KindQuestion, true},
		{"agy question", agentstate.NeedsYou, agentstate.ReasonHookPrompt, "ask_question", agentstate.DialogQuestion, nil, KindQuestion, false},
		{"MCP server question, no tool", agentstate.NeedsYou, agentstate.ReasonHookPrompt, "", agentstate.DialogQuestion, nil, KindQuestion, false},
		{"agy prompt read from silence", agentstate.NeedsYou, agentstate.ReasonHookPrompt, "run_command", agentstate.DialogPermission, screenOf(t, "agy-permission.bin", 120, 32, 0), KindPermission, true},
		{"prompt not drawn yet", agentstate.NeedsYou, agentstate.ReasonHookPrompt, "Bash", agentstate.DialogPermission, nil, KindPermission, false},
		{"blocked report", agentstate.NeedsYou, agentstate.ReasonReportBlocked, "", "", question, KindQuestion, false},
		{"turn error", agentstate.NeedsYou, agentstate.ReasonHookError, "", "", nil, KindQuestion, false},
		{"done report", agentstate.Done, agentstate.ReasonReportDone, "", "", nil, KindFinished, false},
		{"turn ended", agentstate.Waiting, agentstate.ReasonHookTurnEnded, "", "", nil, KindFinished, false},
		{"stuck", agentstate.Stuck, agentstate.ReasonNoProgress, "", "", nil, KindStuck, false},
		{"fresh session", agentstate.Waiting, agentstate.ReasonHookSessionStart, "", "", nil, "", false},
		{"pause without hooks", agentstate.Waiting, agentstate.ReasonQuiet, "", "", nil, "", false},
		{"working", agentstate.Working, agentstate.ReasonHookTool, "Bash", "", nil, "", false},
		{"offline", agentstate.Offline, agentstate.ReasonExited, "", "", nil, "", false},
	}
	for _, c := range cases {
		it, ok := FromTerminal(Terminal{SessionID: "s1", State: c.state, Reason: c.reason, Tool: c.tool, Dialog: c.dialog, Since: since, Screen: c.screen})
		if c.kind == "" {
			if ok {
				t.Errorf("%s: in the inbox as %q, want it left out", c.name, it.Kind)
			}
			continue
		}
		if !ok || it.Kind != c.kind {
			t.Errorf("%s: kind = %q (in inbox %v), want %q", c.name, it.Kind, ok, c.kind)
			continue
		}
		if (it.Prompt != nil) != c.withPrompt {
			t.Errorf("%s: prompt = %+v, want one: %v", c.name, it.Prompt, c.withPrompt)
		}
		if it.Prompt != nil && it.Tail != nil {
			t.Errorf("%s: an item with its dialog carries a tail too", c.name)
		}
	}
	// A blocked report says what the agent needs in its last lines: they come with the item.
	it, _ := FromTerminal(Terminal{SessionID: "s1", State: agentstate.NeedsYou, Reason: agentstate.ReasonReportBlocked, Since: since,
		Screen: screenOf(t, "claude-prompts.bin", 120, 34, claudeTurnEnded)})
	if len(it.Tail) == 0 || !strings.HasPrefix(it.Tail[len(it.Tail)-1], "✻ Baked") {
		t.Errorf("blocked item tail = %q", it.Tail)
	}
}

// The item's ID is what an answer names: it changes when the terminal enters a state again, so an
// answer meant for one prompt cannot reach the next one.
func TestFromTerminal_IDChangesWithEachPrompt(t *testing.T) {
	at := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	a, _ := FromTerminal(Terminal{SessionID: "s1", State: agentstate.NeedsYou, Reason: agentstate.ReasonHookPrompt, Since: at})
	again, _ := FromTerminal(Terminal{SessionID: "s1", State: agentstate.NeedsYou, Reason: agentstate.ReasonHookPrompt, Since: at})
	next, _ := FromTerminal(Terminal{SessionID: "s1", State: agentstate.NeedsYou, Reason: agentstate.ReasonHookPrompt, Since: at.Add(3 * time.Second)})
	other, _ := FromTerminal(Terminal{SessionID: "s2", State: agentstate.NeedsYou, Reason: agentstate.ReasonHookPrompt, Since: at})
	if a.ID != again.ID {
		t.Errorf("the same prompt has IDs %q and %q", a.ID, again.ID)
	}
	if a.ID == next.ID || a.ID == other.ID {
		t.Errorf("different prompts share an ID: %q, %q, %q", a.ID, next.ID, other.ID)
	}
}

func TestSort_MostUrgentThenLongestWaiting(t *testing.T) {
	t0 := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	items := []Item{
		{ID: "mention", Kind: KindMention, Since: t0},
		{ID: "stuck", Kind: KindStuck, Since: t0},
		{ID: "finished", Kind: KindFinished, Since: t0},
		{ID: "question", Kind: KindQuestion, Since: t0},
		{ID: "new permission", Kind: KindPermission, Since: t0.Add(time.Minute)},
		{ID: "old permission", Kind: KindPermission, Since: t0},
	}
	Sort(items)
	var got []string
	for _, it := range items {
		got = append(got, it.ID)
	}
	want := []string{"old permission", "new permission", "question", "finished", "stuck", "mention"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order = %q, want %q", got, want)
	}
}
