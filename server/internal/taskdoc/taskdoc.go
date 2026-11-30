// Package taskdoc edits a bubble's TASK.md: the task sheet the Cockpit shows in its "Tarea" tab and
// the agent working in the bubble reads. The file stays plain Markdown that anyone can edit by
// hand; this package only finds its "## " sections and its task-list checkboxes, so older files
// (with "Objetivo" and "Requerimientos") keep working.
package taskdoc

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
)

// Section is one of the sections the Cockpit and the MCP tools edit by name.
type Section string

const (
	SectionDescription Section = "description"
	SectionCriteria    Section = "criteria"
	SectionNotes       Section = "notes"
)

// MaxSize is the largest TASK.md the API accepts.
const MaxSize = 256 << 10

var (
	ErrUnknownSection   = errors.New("sección desconocida: usa description, criteria o notes")
	ErrCheckboxNotFound = errors.New("esa casilla ya no existe en TASK.md")
	ErrTooLarge         = errors.New("TASK.md supera el tamaño máximo (256 KB)")
)

// sectionDefs lists the editable sections in the order they are inserted when missing, with the
// heading a new section gets and the headings (normalized) that already count as that section.
var sectionDefs = []struct {
	kind    Section
	heading string
	aliases []string
}{
	{SectionDescription, "Descripción", []string{"descripcion", "objetivo", "description", "descripcion de la tarea"}},
	{SectionCriteria, "Criterios de aceptación", []string{"criterios de aceptacion", "criterios", "requerimientos", "requisitos", "acceptance criteria"}},
	{SectionNotes, "Notas de trabajo", []string{"notas de trabajo", "notas", "notes"}},
}

// ParseSection validates a section name coming from the API or an MCP tool.
func ParseSection(s string) (Section, error) {
	k := Section(strings.ToLower(strings.TrimSpace(s)))
	for _, d := range sectionDefs {
		if d.kind == k {
			return k, nil
		}
	}
	return "", ErrUnknownSection
}

// Hash identifies a version of the content, so a save can tell that the file changed meanwhile
// (an agent edited it, or another window saved first).
func Hash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:8])
}

var (
	// checkboxRe matches a GFM task-list item; like Markdown renderers, it needs a space after "]".
	checkboxRe = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+\[([ xX])\]\s`)
	fenceRe    = regexp.MustCompile("^\\s*(```|~~~)")
)

type heading struct {
	line  int
	level int     // 1 or 2; deeper headings stay inside their section
	kind  Section // "" when it is not one of the editable sections
}

type scanResult struct {
	headings []heading
	boxes    []int // line index of each task-list checkbox, in document order
}

// scan finds the level-1/2 headings and the checkboxes outside fenced code blocks.
func scan(lines []string) scanResult {
	var res scanResult
	inFence := false
	for i, raw := range lines {
		l := strings.TrimRight(raw, "\r")
		if fenceRe.MatchString(l) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		switch {
		case strings.HasPrefix(l, "## "):
			res.headings = append(res.headings, heading{line: i, level: 2, kind: kindOf(l[3:])})
		case strings.HasPrefix(l, "# "):
			res.headings = append(res.headings, heading{line: i, level: 1})
		case checkboxRe.MatchString(l):
			res.boxes = append(res.boxes, i)
		}
	}
	return res
}

func kindOf(title string) Section {
	n := normalize(title)
	for _, d := range sectionDefs {
		for _, a := range d.aliases {
			if n == a {
				return d.kind
			}
		}
	}
	return ""
}

var accentReplacer = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u")

// normalize lowercases, drops Spanish accents and trailing colons, and collapses spaces.
func normalize(s string) string {
	s = accentReplacer.Replace(strings.ToLower(s))
	return strings.Join(strings.Fields(strings.TrimRight(strings.TrimSpace(s), ":")), " ")
}

func splitLines(content string) []string {
	if content == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(content, "\n"), "\n")
}

func joinLines(lines []string) string {
	return strings.Join(lines, "\n") + "\n"
}

// sectionEnd is the line where the section that starts at headings[i] ends (exclusive).
func sectionEnd(res scanResult, i int, total int) int {
	if i+1 < len(res.headings) {
		return res.headings[i+1].line
	}
	return total
}

// SectionBody returns the body of the first section of that kind, trimmed, or "" if missing.
func SectionBody(content string, kind Section) string {
	lines := splitLines(content)
	res := scan(lines)
	for i, h := range res.headings {
		if h.kind == kind {
			return strings.TrimSpace(strings.Join(lines[h.line+1:sectionEnd(res, i, len(lines))], "\n"))
		}
	}
	return ""
}

// ReplaceSection sets the body of the first section of that kind, keeping its heading. A missing
// section is added before the next editable section that follows it (description, criteria,
// notes), or at the end.
func ReplaceSection(content string, kind Section, body string) (string, error) {
	order := -1
	for i, d := range sectionDefs {
		if d.kind == kind {
			order = i
		}
	}
	if order < 0 {
		return "", ErrUnknownSection
	}
	body = strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	block := []string{""}
	if body != "" {
		block = append(block, strings.Split(body, "\n")...)
		block = append(block, "")
	}

	lines := splitLines(content)
	res := scan(lines)
	for i, h := range res.headings {
		if h.kind == kind {
			out := append([]string{}, lines[:h.line+1]...)
			out = append(out, block...)
			out = append(out, lines[sectionEnd(res, i, len(lines)):]...)
			return joinLines(trimTrailingBlank(out)), nil
		}
	}

	newSection := append([]string{"## " + sectionDefs[order].heading}, block...)
	insertAt := len(lines)
	for _, h := range res.headings {
		if h.level == 2 && h.kind != "" && sectionOrder(h.kind) > order {
			insertAt = h.line
			break
		}
	}
	out := append([]string{}, lines[:insertAt]...)
	if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
		out = append(out, "")
	}
	out = append(out, newSection...)
	if insertAt < len(lines) && len(newSection) > 0 && strings.TrimSpace(newSection[len(newSection)-1]) != "" {
		out = append(out, "")
	}
	out = append(out, lines[insertAt:]...)
	return joinLines(trimTrailingBlank(out)), nil
}

func sectionOrder(kind Section) int {
	for i, d := range sectionDefs {
		if d.kind == kind {
			return i
		}
	}
	return -1
}

func trimTrailingBlank(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// CheckboxCount is the number of task-list checkboxes, in the order Markdown renders them.
func CheckboxCount(content string) int {
	return len(scan(splitLines(content)).boxes)
}

// CheckboxStats returns how many task-list checkboxes there are and how many are checked.
func CheckboxStats(content string) (total, checked int) {
	lines := splitLines(content)
	for _, ln := range scan(lines).boxes {
		total++
		if m := checkboxRe.FindStringSubmatchIndex(strings.TrimRight(lines[ln], "\r")); m != nil && lines[ln][m[2]:m[3]] != " " {
			checked++
		}
	}
	return total, checked
}

// ToggleCheckbox checks or unchecks the index-th task-list checkbox of the document.
func ToggleCheckbox(content string, index int, checked bool) (string, error) {
	lines := splitLines(content)
	boxes := scan(lines).boxes
	if index < 0 || index >= len(boxes) {
		return "", ErrCheckboxNotFound
	}
	ln := boxes[index]
	m := checkboxRe.FindStringSubmatchIndex(lines[ln])
	mark := " "
	if checked {
		mark = "x"
	}
	lines[ln] = lines[ln][:m[2]] + mark + lines[ln][m[3]:]
	return joinLines(lines), nil
}

// CriteriaBody turns a list of criteria into task-list lines. A criterion whose text is already a
// checked box anywhere in previous stays checked, so re-importing them from the tracker keeps
// the progress.
func CriteriaBody(items []string, previous string) string {
	done := map[string]bool{}
	for _, l := range splitLines(previous) {
		l = strings.TrimRight(l, "\r")
		if m := checkboxRe.FindStringSubmatchIndex(l); m != nil && strings.EqualFold(l[m[2]:m[3]], "x") {
			done[normalize(l[m[1]:])] = true
		}
	}
	var b strings.Builder
	for _, it := range items {
		it = strings.TrimSpace(it)
		it = strings.TrimSpace(checkboxPrefixRe.ReplaceAllString(it, ""))
		if it == "" {
			continue
		}
		mark := " "
		if done[normalize(it)] {
			mark = "x"
		}
		b.WriteString("- [" + mark + "] " + it + "\n")
	}
	return b.String()
}

// checkboxPrefixRe strips a "- [ ]" or "- " the caller may already have put on an item.
var checkboxPrefixRe = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s+(?:\[[ xX]\]\s*)?`)
