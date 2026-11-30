package project

import (
	"hash/fnv"
	"regexp"
	"strings"
)

// maxShortName bounds the label shown on sidebar chips.
const maxShortName = 40

var colorRe = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// palette is used for projects without their own color: readable on the dark Cockpit theme and
// distinct from each other.
var palette = []string{
	"#a855f7", // purple
	"#38bdf8", // sky
	"#10b981", // green
	"#f59e0b", // amber
	"#f43f5e", // rose
	"#6366f1", // indigo
	"#14b8a6", // teal
	"#ec4899", // pink
}

// checkColor accepts "" (derived color) or a #rrggbb hex value, returned in lowercase.
func checkColor(c string) (string, error) {
	c = strings.ToLower(strings.TrimSpace(c))
	if c == "" || colorRe.MatchString(c) {
		return c, nil
	}
	return "", invalid("'color' debe ser un color hexadecimal #rrggbb (recibí %q)", c)
}

// DefaultColor is the stable palette color of a project ID.
func DefaultColor(id string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(id)))
	return palette[h.Sum32()%uint32(len(palette))]
}

// DisplayColor is the project's color, or the one derived from its ID.
func (p Project) DisplayColor() string {
	if p.Color != "" {
		return p.Color
	}
	return DefaultColor(p.ID)
}

// DisplayShortName is the project's short name, or its name.
func (p Project) DisplayShortName() string {
	if p.ShortName != "" {
		return p.ShortName
	}
	return p.Name
}

// BubbleLink ties a bubble to the project task it belongs to (the sidebar's reverse map).
type BubbleLink struct {
	BubbleID   string `json:"bubbleId"`
	ProjectID  string `json:"projectId"`
	Name       string `json:"name"`
	ShortName  string `json:"shortName"`
	Color      string `json:"color"`
	TaskKey    string `json:"taskKey"`
	ExternalID string `json:"externalId,omitempty"`
	Title      string `json:"title"`
	Status     Status `json:"status"`
	URL        string `json:"url,omitempty"` // the task's ticket in the external tracker
	PhaseID    string `json:"phaseId"`
	PhaseName  string `json:"phaseName"`
	PhaseOrder int    `json:"phaseOrder"`
}

// Links returns, for each task of p that has a bubble among bubbles (matched like the view does),
// the link of that bubble. A bubble matched by several tasks keeps the first one in project order.
// External tasks never get a bubble.
func Links(p Project, bubbles []BubbleInfo) []BubbleLink {
	var out []BubbleLink
	seen := map[string]bool{}
	for _, t := range p.Tasks {
		if t.External {
			continue
		}
		b := MatchTaskBubble(t, bubbles)
		if b == nil || seen[b.ID] {
			continue
		}
		seen[b.ID] = true
		ph, _ := p.FindPhase(t.PhaseID)
		out = append(out, BubbleLink{
			BubbleID: b.ID, ProjectID: p.ID, Name: p.Name, ShortName: p.DisplayShortName(), Color: p.DisplayColor(),
			TaskKey: t.Key, ExternalID: t.ExternalID, Title: t.Title, Status: t.Status, URL: t.URL,
			PhaseID: ph.ID, PhaseName: ph.Name, PhaseOrder: ph.Order,
		})
	}
	return out
}
