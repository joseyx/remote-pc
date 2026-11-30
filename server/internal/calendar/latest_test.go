package calendar

import (
	"testing"
	"time"
)

func TestLatestHandoff(t *testing.T) {
	m := NewManager(t.TempDir())
	t0 := time.Date(2026, 1, 5, 18, 0, 0, 0, time.UTC)
	m.handoffs = map[string][]HandoffItem{
		"2026-01-05": {
			{ID: "a", Date: "2026-01-05", Time: "18:00", BubbleID: "demo-prj-1", Pending: "viejo", CreatedAt: t0},
			{ID: "b", Date: "2026-01-05", Time: "18:00", BubbleID: "demo-prj-2", Pending: "otra bubble", CreatedAt: t0},
		},
		"2026-01-07": {
			{ID: "c", Date: "2026-01-07", Time: "09:30", BubbleID: "demo-prj-1", Pending: "mañana", CreatedAt: t0},
			{ID: "d", Date: "2026-01-07", Time: "17:45", BubbleID: "demo-prj-1", Pending: "tarde", CreatedAt: t0},
		},
		"2026-01-06": {
			{ID: "e", Date: "2026-01-06", Time: "23:59", BubbleID: "demo-prj-1", Pending: "anteayer", CreatedAt: t0},
		},
	}

	h, ok := m.LatestHandoff("demo-prj-1")
	if !ok || h.ID != "d" {
		t.Errorf("LatestHandoff = %+v, %v; want d", h, ok)
	}
	if _, ok := m.LatestHandoff("demo-prj-9"); ok {
		t.Error("a bubble without handoffs must return false")
	}
	if _, ok := m.LatestHandoff(""); ok {
		t.Error("an empty id must return false")
	}
}
