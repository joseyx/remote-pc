package attention

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Prompt is a dialog an agent CLI shows to ask the user something: a permission prompt or a
// question, read from the terminal's screen.
type Prompt struct {
	// Text is the dialog above its options, one entry per screen line: what it asks, such as the
	// tool and its command and then "Do you want to proceed?".
	Text []string `json:"text"`
	// Options are the dialog's numbered choices, in order.
	Options []Option `json:"options"`
	// Hint is the line of key hints under the options, as the CLI words it.
	Hint string `json:"hint,omitempty"`
}

// Option is one numbered choice of a Prompt.
type Option struct {
	Number int    `json:"number"`
	Label  string `json:"label"`
	// Detail holds the lines under the option, such as the description of a question's answer.
	Detail string `json:"detail,omitempty"`
	// Selected marks the option the dialog's cursor is on: the one Enter picks.
	Selected bool `json:"selected,omitempty"`
}

// optionLine matches a numbered choice, with the dialog's cursor marker on the selected one:
// "> 1. Yes" (Claude Code, Antigravity CLI), "❯ 1. Yes", "  2. No".
var optionLine = regexp.MustCompile(`^(\s*)([>❯›▶→]\s*)?(\d{1,2})\.\s+(\S.*)$`)

const (
	// maxTextLines caps how far above its options a dialog's text is looked for.
	maxTextLines = 15
	// maxLinesBelow is how many lines a dialog may have under its options (the key hints, an
	// agent's status bar) and still be the one the CLI shows: an older list further up the screen
	// is not a prompt.
	maxLinesBelow = 4
)

// ParsePrompt finds the dialog an agent CLI shows at the bottom of a terminal screen: a numbered
// list with the cursor on one option, the text above it up to the line that frames it, and the
// key hints below. Claude Code and Antigravity CLI draw their permission prompts and questions
// this way. It returns nil when the screen shows no such dialog.
func ParsePrompt(lines []string) *Prompt {
	var found *Prompt
	for i := range lines {
		if m := optionLine.FindStringSubmatch(lines[i]); m != nil && m[3] == "1" {
			if p := parseDialog(lines, i); p != nil {
				found = p // keep the lowest: the dialog the CLI draws last
			}
		}
	}
	return found
}

func parseDialog(lines []string, first int) *Prompt {
	col := digitColumn(lines[first])
	p := &Prompt{}
	end := first
	for ; end < len(lines); end++ {
		line := lines[end]
		if m := optionLine.FindStringSubmatch(line); m != nil && digitColumn(line) == col {
			if n, _ := strconv.Atoi(m[3]); n != len(p.Options)+1 {
				break
			}
			p.Options = append(p.Options, Option{
				Number:   len(p.Options) + 1,
				Label:    strings.TrimSpace(m[4]),
				Selected: m[2] != "",
			})
			continue
		}
		if strings.TrimSpace(line) == "" || len(p.Options) == 0 || indent(line) <= col {
			break
		}
		// A line indented under an option belongs to it: a description, or its label wrapped.
		o := &p.Options[len(p.Options)-1]
		o.Detail = strings.TrimSpace(o.Detail + " " + strings.TrimSpace(line))
	}
	if len(p.Options) < 2 || selectedCount(p.Options) != 1 {
		return nil
	}

	below := 0
	for _, line := range lines[end:] {
		if t := strings.TrimSpace(line); t != "" {
			below++
			if p.Hint == "" && below == 1 && strings.Contains(t, "·") {
				p.Hint = t
			}
		}
	}
	if below > maxLinesBelow {
		return nil
	}

	for k := first - 1; k >= 0 && k >= first-maxTextLines; k-- {
		t := strings.TrimSpace(lines[k])
		if isRule(t) {
			if isDashedRule(t) {
				continue // the box Claude Code draws around a command, inside the dialog
			}
			break // the line that frames the dialog
		}
		if t != "" {
			p.Text = append([]string{t}, p.Text...)
		}
	}
	return p
}

func selectedCount(opts []Option) int {
	n := 0
	for _, o := range opts {
		if o.Selected {
			n++
		}
	}
	return n
}

// digitColumn is the column of the option number in an option line.
func digitColumn(line string) int {
	for i, r := range []rune(line) {
		if r >= '0' && r <= '9' {
			return i
		}
	}
	return -1
}

func indent(line string) int {
	n := 0
	for _, r := range line {
		if r != ' ' {
			break
		}
		n++
	}
	return n
}

// isRule reports whether t is a horizontal line drawn with box characters, as CLIs frame their
// dialogs and input boxes.
func isRule(t string) bool {
	if utf8.RuneCountInString(t) < 10 {
		return false
	}
	for _, r := range t {
		if !strings.ContainsRune("─━═╌┄┈╍┅-—_", r) {
			return false
		}
	}
	return true
}

func isDashedRule(t string) bool {
	return strings.ContainsAny(t, "╌┄┈╍┅")
}

// Tail returns the last n lines with text on a terminal screen, leaving out an agent CLI's input
// box and the status lines under it (Claude Code and Antigravity CLI draw a "> " line between two
// rules at the bottom), and the rules themselves.
func Tail(lines []string, n int) []string {
	end := len(lines)
	for i := len(lines) - 1; i > 0; i-- {
		t := strings.TrimSpace(lines[i])
		if (strings.HasPrefix(t, ">") || strings.HasPrefix(t, "❯")) && isRule(strings.TrimSpace(lines[i-1])) {
			end = i - 1
			break
		}
	}
	var out []string
	for i := end - 1; i >= 0 && len(out) < n; i-- {
		t := strings.TrimRight(lines[i], " ")
		if strings.TrimSpace(t) == "" || isRule(strings.TrimSpace(t)) {
			continue
		}
		out = append([]string{t}, out...)
	}
	return out
}
