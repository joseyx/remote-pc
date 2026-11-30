package project

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestColorAndShortName(t *testing.T) {
	m, _ := newManager(t)
	def := demoDef(t)
	def.Color = "#12345G"
	var ve *ValidationError
	if _, err := m.Create(def, t0); !errors.As(err, &ve) || !strings.Contains(err.Error(), "#rrggbb") {
		t.Fatalf("bad color = %v", err)
	}
	def.Color = "red"
	if _, err := m.Create(def, t0); err == nil {
		t.Fatal("a color name must be rejected")
	}

	// No color nor short name: a stable palette color and the name.
	def.Color = ""
	p, err := m.Create(def, t0)
	if err != nil {
		t.Fatal(err)
	}
	if p.Color != "" || p.DisplayColor() != DefaultColor("demo") || p.DisplayShortName() != "Demo" {
		t.Errorf("fallbacks: color %q display %q short %q", p.Color, p.DisplayColor(), p.DisplayShortName())
	}
	if DefaultColor("demo") != DefaultColor("DEMO") || !colorRe.MatchString(DefaultColor("otro")) {
		t.Error("the derived color must be stable and a valid hex")
	}
	inPalette := false
	for _, c := range palette {
		inPalette = inPalette || c == DefaultColor("demo")
	}
	if !inPalette {
		t.Error("the derived color must come from the palette")
	}
	v := Compute(p, ViewOptions{Today: "2026-11-30"})
	s := Summarize(p, ViewOptions{Today: "2026-11-30"})
	if v.Color != DefaultColor("demo") || v.ShortName != "Demo" || s.Color != v.Color || s.ShortName != "Demo" {
		t.Errorf("view %q/%q summary %q/%q", v.Color, v.ShortName, s.Color, s.ShortName)
	}

	// Explicit values are normalized and win.
	var withColor Definition
	raw := strings.Replace(demoJSON, `"name": "Demo",`, `"name": "Demo", "color": " #A855F7 ", "shortName": "Dm",`, 1)
	if err := json.Unmarshal([]byte(raw), &withColor); err != nil {
		t.Fatal(err)
	}
	if p, err = m.Replace("demo", withColor, t0); err != nil || p.Color != "#a855f7" || p.DisplayShortName() != "Dm" {
		t.Fatalf("replace with color = %+v %v", p, err)
	}
	// A re-import without the keys keeps them; explicit "" clears them.
	if p, err = m.Replace("demo", demoDef(t), t0); err != nil || p.Color != "#a855f7" || p.ShortName != "Dm" {
		t.Fatalf("re-import without color = %q %q %v", p.Color, p.ShortName, err)
	}
	var cleared Definition
	_ = json.Unmarshal([]byte(strings.Replace(demoJSON, `"name": "Demo",`, `"name": "Demo", "color": "", "shortName": "",`, 1)), &cleared)
	if p, err = m.Replace("demo", cleared, t0); err != nil || p.Color != "" || p.ShortName != "" {
		t.Fatalf("explicit clear = %q %q %v", p.Color, p.ShortName, err)
	}
}

func TestLinks(t *testing.T) {
	m, _ := newManager(t)
	def := demoDef(t)
	def.Color, def.ShortName = "#10b981", "Dm"
	p, err := m.Create(def, t0)
	if err != nil {
		t.Fatal(err)
	}
	bubbles := []BubbleInfo{
		{ID: "ws-root", Name: "Demo", Branch: "main"},
		// Matches both F0-01 (PRJ-101) and F1-01 (PRJ-201): the first task in project order keeps it.
		{ID: "ws-hotfix-prj-101", Name: "hotfix-PRJ-101-PRJ-201", Branch: "hotfix/PRJ-101-PRJ-201", IsWorktree: true},
		{ID: "ws-prj-103", Name: "PRJ-103", Branch: "hotfix/PRJ-103", IsWorktree: true},
		{ID: "ws-otr-7", Name: "OTR-7", Branch: "OTR-7", IsWorktree: true}, // external task: never linked
	}
	links := Links(p, bubbles)
	if len(links) != 2 {
		t.Fatalf("links = %+v", links)
	}
	l := links[0]
	if l.BubbleID != "ws-hotfix-prj-101" || l.TaskKey != "F0-01" || l.ExternalID != "PRJ-101" || l.ProjectID != "demo" ||
		l.Name != "Demo" || l.ShortName != "Dm" || l.Color != "#10b981" || l.Status != StatusDone ||
		l.PhaseID != "F0" || l.PhaseName != "Fase 0" || l.PhaseOrder != 1 || l.Title != "Primera" {
		t.Errorf("link = %+v", l)
	}
	if links[1].BubbleID != "ws-prj-103" || links[1].TaskKey != "F0-03" {
		t.Errorf("second link = %+v", links[1])
	}
	if got := Links(p, nil); len(got) != 0 {
		t.Errorf("no bubbles, no links: %+v", got)
	}
}
