package main

import (
	"fmt"

	"github.com/charmbracelet/lipgloss"
)

var (
	highStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#F7768E")).Bold(true)
	midStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFD080"))
	lowStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
)

// rankTagWidth is the list column for importance ("● ").
const rankTagWidth = 2

// rankGlyph is n's importance mark: ▲/■/▼ for your own rank, ● for a
// score learned from others, blank when there is nothing to go on.
func (m *model) rankGlyph(n notification) (string, lipgloss.Style) {
	switch m.rank.MyRank(n) {
	case rankHigh:
		return "▲", highStyle
	case rankNormal:
		return "■", midStyle
	case rankLow:
		return "▼", lowStyle
	}
	p, ev := m.rank.Score(n)
	switch {
	case ev == 0:
		return " ", lowStyle
	case p >= scoreHigh:
		return "●", highStyle
	case p <= scoreLow:
		return "●", lowStyle
	}
	return "●", midStyle
}

func (m *model) rankTag(n notification) string {
	g, st := m.rankGlyph(n)
	return st.Render(g) + " "
}

func (m *model) rankTagPlain(n notification) string {
	g, _ := m.rankGlyph(n)
	return g + " "
}

// rankLine is the detail panel's line on n's importance.
func (m *model) rankLine(n notification) string {
	p, ev := m.rank.Score(n)
	if ev == 0 {
		return dimStyle.Render("importance: not ranked yet (1 high, 2 normal, 3 low)")
	}
	g, st := m.rankGlyph(n)
	s := st.Render(fmt.Sprintf("%s importance %.0f%%", g, p*100))
	if m.rank.MyRank(n) != 0 {
		return s + dimStyle.Render(" · your rank (same key again to undo)")
	}
	return s + dimStyle.Render(" · from "+m.rank.Explain(n))
}

// rankSelected ranks the selected notification; low also marks it read,
// so 3 clears the list as it teaches.
func (m *model) rankSelected(level int) {
	n, ok := m.selected()
	if !ok {
		return
	}
	m.rank.Rank(n, level)
	if m.rank.MyRank(n) == rankLow {
		m.setRead(n.UUID, true)
	}
	m.cursor = resolveCursor(m.visible(), n.UUID, m.cursor)
}

// dismissLow marks read every unread notification scored low; the first
// D asks, the second does it.
func (m *model) dismissLow() {
	var ids []string
	for _, n := range m.items {
		if p, ev := m.rank.Score(n); !n.Read && ev > 0 && p <= scoreLow {
			ids = append(ids, n.UUID)
		}
	}
	if len(ids) == 0 {
		m.status = "nothing scored low yet: rank noise 3 first"
		return
	}
	if !m.confirmD {
		m.confirmD = true
		m.status = fmt.Sprintf("D again: mark %d low-importance notifications read", len(ids))
		return
	}
	m.confirmD = false
	for _, id := range ids {
		m.setRead(id, true)
	}
	m.cursor = 0
	m.status = fmt.Sprintf("marked %d low-importance notifications read", len(ids))
}
