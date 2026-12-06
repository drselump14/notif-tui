package main

import (
	"fmt"

	"github.com/charmbracelet/lipgloss"
)

// rankStyles color each level, critical to noise.
var rankStyles = [numRanks + 1]lipgloss.Style{
	lipgloss.NewStyle(),
	lipgloss.NewStyle().Foreground(lipgloss.Color("#F7768E")).Bold(true), // critical: red
	lipgloss.NewStyle().Foreground(lipgloss.Color("#FF9E64")).Bold(true), // high: orange
	lipgloss.NewStyle().Foreground(lipgloss.Color("#FFD080")),            // normal: yellow
	lipgloss.NewStyle().Foreground(lipgloss.Color("#6D7891")),            // low: slate
	lipgloss.NewStyle().Foreground(lipgloss.Color("240")),                // noise: dark gray
}

// rankTagWidth is the list column for importance ("● ").
const rankTagWidth = 2

// rankGlyph is n's importance mark: the digit of your own rank, ● in the
// color of the level a learned score is closest to, blank with nothing
// to go on.
func (m *model) rankGlyph(n notification) (string, lipgloss.Style) {
	if l := m.rank.MyRank(n); l != 0 {
		return fmt.Sprint(l), rankStyles[l]
	}
	p, ev := m.rank.Score(n)
	if ev == 0 {
		return " ", rankStyles[rankNormal]
	}
	return "●", rankStyles[bandOf(p)]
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
		return dimStyle.Render("importance: not ranked yet (1 critical … 5 noise)")
	}
	b := bandOf(p)
	if l := m.rank.MyRank(n); l != 0 {
		return rankStyles[l].Render(fmt.Sprintf("%d %s", l, rankNames[l])) +
			dimStyle.Render(" · your rank (same key again to undo)")
	}
	return rankStyles[b].Render(fmt.Sprintf("● %s (%.0f%%)", rankNames[b], p*100)) +
		dimStyle.Render(" · from "+m.rank.Explain(n))
}

// rankSelected ranks the selected notification; low and noise also mark
// it read, so 4/5 clear the list as they teach.
func (m *model) rankSelected(level int) {
	n, ok := m.selected()
	if !ok {
		return
	}
	m.rank.Rank(n, level)
	if m.rank.MyRank(n) >= rankLow {
		m.setRead(n.UUID, true)
	}
	m.cursor = resolveCursor(m.visible(), n.UUID, m.cursor)
}

// dismissLow marks read every unread notification scored low or noise;
// the first D asks, the second does it.
func (m *model) dismissLow() {
	var ids []string
	for _, n := range m.items {
		if p, ev := m.rank.Score(n); !n.Read && ev > 0 && bandOf(p) >= rankLow {
			ids = append(ids, n.UUID)
		}
	}
	if len(ids) == 0 {
		m.status = "nothing scored low yet: rank noise 4 or 5 first"
		return
	}
	if !m.confirmD {
		m.confirmD = true
		m.status = fmt.Sprintf("D again: mark %d low/noise notifications read", len(ids))
		return
	}
	m.confirmD = false
	for _, id := range ids {
		m.setRead(id, true)
	}
	m.cursor = 0
	m.status = fmt.Sprintf("marked %d low/noise notifications read", len(ids))
}
