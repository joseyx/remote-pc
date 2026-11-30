package calendar

// LatestHandoff returns the most recent handoff saved for the bubble (by date, then time, then
// creation), or false if it has none.
func (m *Manager) LatestHandoff(bubbleID string) (HandoffItem, bool) {
	if bubbleID == "" {
		return HandoffItem{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	var best HandoffItem
	found := false
	for _, items := range m.handoffs {
		for _, h := range items {
			if h.BubbleID != bubbleID {
				continue
			}
			if !found || handoffAfter(h, best) {
				best, found = h, true
			}
		}
	}
	return best, found
}

func handoffAfter(a, b HandoffItem) bool {
	if a.Date != b.Date {
		return a.Date > b.Date
	}
	if a.Time != b.Time {
		return a.Time > b.Time
	}
	return a.CreatedAt.After(b.CreatedAt)
}
