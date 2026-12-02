// Package notes keeps personal Markdown notes (tips, commands, lessons worth remembering across
// projects). The Cockpit shows them in the "💡 Notas" tab and agents write them through MCP.
//
// Each note is one file <dir>/<id>.md with a small front matter:
//
//	---
//	title: "Ahorro de cuota"
//	tags: [agentes, cuota]
//	created: 2026-12-02T16:40:00-06:00
//	updated: 2026-12-02T16:40:00-06:00
//	---
//	<Markdown body>
//
// Files written by hand or by another program load too: without front matter the title is the
// first "# " heading of the body, or the file name. Deleting moves the file to <dir>/.papelera.
package notes

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxTitle is the longest title, in characters.
	MaxTitle = 200
	// MaxBody is the largest body, in bytes.
	MaxBody = 256 << 10
	// MaxTags is how many tags a note keeps.
	MaxTags = 20
	// maxTag is the longest tag, in characters.
	maxTag = 40
	// maxIDLen bounds the ids derived from titles.
	maxIDLen = 60
	// excerptLen is the length of the preview shown in the list, in characters.
	excerptLen = 160
)

var (
	ErrNotFound = errors.New("nota no encontrada")
	// ErrConflict means the note changed after the caller read it (baseHash no longer matches).
	ErrConflict = errors.New("la nota cambió desde que la abriste; vuelve a cargarla")

	validID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)
)

// ValidationError is an invalid input (empty title, body too large...).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, args...)}
}

// Note is a full note.
type Note struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Tags    []string  `json:"tags"`
	Body    string    `json:"body"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	// Hash identifies the version on disk: send it back as baseHash to detect concurrent edits.
	Hash string `json:"hash"`
	Path string `json:"path"`
}

// Summary is a note as listed: no body, a short excerpt instead.
type Summary struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Tags    []string  `json:"tags"`
	Excerpt string    `json:"excerpt"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// TagCount is a tag and how many notes carry it.
type TagCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func (n Note) summary() Summary {
	return Summary{ID: n.ID, Title: n.Title, Tags: n.Tags, Excerpt: excerpt(n.Body), Created: n.Created, Updated: n.Updated}
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ---------------------------------------------------------------------------
// Validation and normalization
// ---------------------------------------------------------------------------

// CleanTitle trims a title and joins its lines.
func CleanTitle(title string) string {
	return strings.Join(strings.Fields(title), " ")
}

func validateTitle(title string) error {
	if title == "" {
		return invalid("la nota necesita un título")
	}
	if utf8.RuneCountInString(title) > MaxTitle {
		return invalid("el título supera los %d caracteres", MaxTitle)
	}
	return nil
}

func validateBody(body string) error {
	if len(body) > MaxBody {
		return invalid("el contenido supera los %d KB", MaxBody>>10)
	}
	if !utf8.ValidString(body) {
		return invalid("el contenido no es texto UTF-8 válido")
	}
	return nil
}

// NormalizeTags lowercases the tags, drops a leading "#", turns spaces into "-", removes
// duplicates and keeps their order. A tag can only carry letters, digits, "-", "_" and "/".
func NormalizeTags(tags []string) ([]string, error) {
	out := make([]string, 0, len(tags))
	seen := map[string]bool{}
	for _, raw := range tags {
		t := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "#")))
		t = strings.Join(strings.Fields(t), "-")
		if t == "" || seen[t] {
			continue
		}
		for _, r := range t {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' && r != '/' {
				return nil, invalid("la etiqueta %q tiene caracteres no permitidos (solo letras, números, -, _ y /)", raw)
			}
		}
		if utf8.RuneCountInString(t) > maxTag {
			return nil, invalid("la etiqueta %q supera los %d caracteres", raw, maxTag)
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) > MaxTags {
		return nil, invalid("una nota admite hasta %d etiquetas", MaxTags)
	}
	return out, nil
}

// ValidID reports whether id can name a note file (no path separators or dots).
func ValidID(id string) bool { return validID.MatchString(id) }

var accentFold = strings.NewReplacer(
	"á", "a", "à", "a", "ä", "a", "â", "a", "é", "e", "è", "e", "ë", "e", "ê", "e",
	"í", "i", "ì", "i", "ï", "i", "î", "i", "ó", "o", "ò", "o", "ö", "o", "ô", "o",
	"ú", "u", "ù", "u", "ü", "u", "û", "u", "ñ", "n", "ç", "c",
)

// fold lowercases s and removes the accents, for searching and for ids.
func fold(s string) string { return accentFold.Replace(strings.ToLower(s)) }

// slug derives a file id from a title: "Ahorro de cuota (Pro)" -> "ahorro-de-cuota-pro".
func slug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range fold(title) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > maxIDLen {
		s = strings.Trim(s[:maxIDLen], "-")
	}
	if s == "" {
		s = "nota"
	}
	return s
}

// ---------------------------------------------------------------------------
// File format
// ---------------------------------------------------------------------------

// parse reads a note file. Unknown front matter keys are ignored.
func parse(id string, data []byte, modTime time.Time) Note {
	n := Note{ID: id, Hash: hashOf(data), Created: modTime, Updated: modTime}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.TrimPrefix(text, string(rune(0xFEFF))) // byte order mark of some editors
	body := text
	if strings.HasPrefix(text, "---\n") {
		if end := strings.Index(text[4:], "\n---"); end >= 0 {
			rest := text[4+end+4:]
			if rest == "" || rest[0] == '\n' {
				parseFrontMatter(&n, text[4:4+end])
				body = strings.TrimPrefix(rest, "\n")
			}
		}
	}
	n.Body = strings.TrimLeft(body, "\n")
	if n.Title == "" {
		n.Title = firstHeading(n.Body)
	}
	if n.Title == "" {
		n.Title = id
	}
	if n.Tags == nil {
		n.Tags = []string{}
	}
	return n
}

func parseFrontMatter(n *Note, fm string) {
	lines := strings.Split(fm, "\n")
	for i := 0; i < len(lines); i++ {
		key, value, ok := strings.Cut(lines[i], ":")
		if !ok || strings.HasPrefix(lines[i], " ") {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch key {
		case "title":
			n.Title = CleanTitle(unquote(value))
		case "tags":
			var raw []string
			if value == "" { // YAML block list: "tags:\n  - a\n  - b"
				for i+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i+1]), "- ") {
					i++
					raw = append(raw, unquote(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), "- "))))
				}
			} else {
				for _, t := range strings.Split(strings.Trim(value, "[]"), ",") {
					raw = append(raw, unquote(strings.TrimSpace(t)))
				}
			}
			if tags, err := NormalizeTags(raw); err == nil {
				n.Tags = tags
			}
		case "created", "updated":
			if t, err := time.Parse(time.RFC3339, unquote(value)); err == nil {
				if key == "created" {
					n.Created = t
				} else {
					n.Updated = t
				}
			}
		}
	}
}

func unquote(v string) string {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		var s string
		if json.Unmarshal([]byte(v), &s) == nil {
			return s
		}
	}
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return strings.ReplaceAll(v[1:len(v)-1], "''", "'")
	}
	return v
}

func firstHeading(body string) string {
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "# ") {
			return CleanTitle(strings.TrimPrefix(line, "# "))
		}
	}
	return ""
}

// render writes a note file. The title goes as a JSON string, which is valid YAML.
func render(n Note) []byte {
	var title bytes.Buffer
	enc := json.NewEncoder(&title)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(n.Title)

	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("title: " + strings.TrimSpace(title.String()) + "\n")
	b.WriteString("tags: [" + strings.Join(n.Tags, ", ") + "]\n")
	b.WriteString("created: " + n.Created.Format(time.RFC3339) + "\n")
	b.WriteString("updated: " + n.Updated.Format(time.RFC3339) + "\n")
	b.WriteString("---\n\n")
	if body := strings.TrimRight(n.Body, " \t\n"); body != "" {
		b.WriteString(body + "\n")
	}
	return []byte(b.String())
}

// excerpt is the first line of text of the body, without Markdown markers.
func excerpt(body string) string {
	inFence := false
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "---") {
			continue
		}
		t = strings.TrimLeft(t, "-*+>0123456789. ")
		t = strings.TrimPrefix(t, "[ ] ")
		t = strings.TrimPrefix(t, "[x] ")
		t = strings.NewReplacer("**", "", "__", "", "`", "").Replace(t)
		if t == "" {
			continue
		}
		if utf8.RuneCountInString(t) > excerptLen {
			r := []rune(t)
			t = strings.TrimSpace(string(r[:excerptLen-1])) + "…"
		}
		return t
	}
	return ""
}

// matches reports whether every word of query appears in the title, the tags or the body,
// ignoring case and accents.
func (n Note) matches(words []string) bool {
	if len(words) == 0 {
		return true
	}
	hay := fold(n.Title + "\n" + strings.Join(n.Tags, " ") + "\n" + n.Body)
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

func hasTag(n Note, tag string) bool {
	for _, t := range n.Tags {
		if t == tag {
			return true
		}
	}
	return false
}

func sortSummaries(s []Summary) {
	sort.SliceStable(s, func(i, j int) bool {
		if !s[i].Updated.Equal(s[j].Updated) {
			return s[i].Updated.After(s[j].Updated)
		}
		return strings.ToLower(s[i].Title) < strings.ToLower(s[j].Title)
	})
}

func countTags(all []Note) []TagCount {
	counts := map[string]int{}
	for _, n := range all {
		for _, t := range n.Tags {
			counts[t]++
		}
	}
	out := make([]TagCount, 0, len(counts))
	for name, c := range counts {
		out = append(out, TagCount{Name: name, Count: c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	return out
}
