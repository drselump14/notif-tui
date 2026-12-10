package main

import (
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/fsnotify/fsnotify"
	"howett.net/plist"
	_ "modernc.org/sqlite"
)

// macOS CFAbsoluteTime epoch: 2001-01-01 00:00:00 UTC
var cfEpoch = time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)

type notification struct {
	RecID    int64
	App      string
	UUID     string
	Title    string
	Subtitle string
	Body     string
	Date     time.Time
	Read     bool
}

func dbPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "Group Containers", "group.com.apple.usernoted", "db2", "db"), nil
}

// readStorePath is our own local overlay, never the Apple notification db:
// writing into usernoted's live db risks corrupting Notification Center state.
func readStorePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".notif-tui", "read.json"), nil
}

func loadReadSet() map[string]bool {
	set := map[string]bool{}
	path, err := readStorePath()
	if err != nil {
		return set
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return set
	}
	var ids []string
	if err := json.Unmarshal(data, &ids); err != nil {
		return set
	}
	for _, id := range ids {
		set[id] = true
	}
	return set
}

func saveReadSet(set map[string]bool) {
	path, err := readStorePath()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o644)
}

func uuidChunks(b []byte) map[string]bool {
	set := make(map[string]bool)
	for i := 0; i+16 <= len(b); i += 16 {
		chunk := b[i : i+16]
		set[string(chunk)] = true
	}
	return set
}

func loadUnread() ([]notification, error) {
	path, err := dbPath()
	if err != nil {
		return nil, err
	}
	dsn := "file:" + path + "?mode=ro&immutable=0&_pragma=busy_timeout(3000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	defer db.Close()

	apps := map[int]string{}
	rows, err := db.Query("SELECT app_id, identifier FROM app")
	if err != nil {
		return nil, fmt.Errorf("query app: %w", err)
	}
	for rows.Next() {
		var id int
		var ident string
		if err := rows.Scan(&id, &ident); err != nil {
			rows.Close()
			return nil, err
		}
		apps[id] = ident
	}
	rows.Close()

	delivered := map[int]map[string]bool{}
	rows, err = db.Query("SELECT app_id, list FROM delivered")
	if err != nil {
		return nil, fmt.Errorf("query delivered: %w", err)
	}
	for rows.Next() {
		var id int
		var blob []byte
		if err := rows.Scan(&id, &blob); err != nil {
			rows.Close()
			return nil, err
		}
		delivered[id] = uuidChunks(blob)
	}
	rows.Close()

	displayed := map[int]map[string]bool{}
	rows, err = db.Query("SELECT app_id, list FROM displayed")
	if err != nil {
		return nil, fmt.Errorf("query displayed: %w", err)
	}
	for rows.Next() {
		var id int
		var blob []byte
		if err := rows.Scan(&id, &blob); err != nil {
			rows.Close()
			return nil, err
		}
		displayed[id] = uuidChunks(blob)
	}
	rows.Close()

	rows, err = db.Query("SELECT rec_id, app_id, uuid, data, delivered_date FROM record")
	if err != nil {
		return nil, fmt.Errorf("query record: %w", err)
	}
	defer rows.Close()

	var out []notification
	for rows.Next() {
		var recID int64
		var appID int
		var uuidBlob, dataBlob []byte
		var reqDate sql.NullFloat64
		if err := rows.Scan(&recID, &appID, &uuidBlob, &dataBlob, &reqDate); err != nil {
			return nil, err
		}

		dSet, okD := delivered[appID]
		if !okD || !dSet[string(uuidBlob)] {
			continue // not currently in Notification Center
		}
		sSet := displayed[appID]
		if sSet != nil && sSet[string(uuidBlob)] {
			continue // already seen/opened
		}

		var parsed map[string]any
		if _, err := plist.Unmarshal(dataBlob, &parsed); err != nil {
			continue
		}
		req, _ := parsed["req"].(map[string]any)
		title, _ := req["titl"].(string)
		subtitle, _ := req["subt"].(string)
		body, _ := req["body"].(string)

		appName := apps[appID]
		if appName == "" {
			appName = fmt.Sprintf("app#%d", appID)
		}

		out = append(out, notification{
			RecID:    recID,
			App:      appName,
			UUID:     fmt.Sprintf("%x", uuidBlob),
			Title:    title,
			Subtitle: subtitle,
			Body:     body,
			Date:     cfEpoch.Add(time.Duration(reqDate.Float64 * float64(time.Second))),
		})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].RecID > out[j].RecID })
	return out, nil
}

func applyReadStatus(items []notification, readSet map[string]bool) {
	for i := range items {
		items[i].Read = readSet[items[i].UUID]
	}
}

// ---- TUI ----

var (
	titleStyle       = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#393939")).Background(lipgloss.Color("#B3CB74")).Padding(0, 1)
	selectedStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#393939")).Background(lipgloss.Color("#B3CB74")).Bold(true)
	unreadStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFD080")).Bold(true)
	readStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("#6D7891"))
	dimStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	helpStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	errStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Bold(true)
	panelBorderStyle = lipgloss.NewStyle().BorderStyle(lipgloss.NormalBorder()).BorderForeground(lipgloss.Color("#6D7891")).BorderLeft(true).PaddingLeft(1)
)

// Solid column colors: gray date, blue source, yellow detail. Green stays
// reserved for the header and the selected-row bar.
var (
	dateStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#A0A8B8"))
	sourceStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#7AA2F7")).Bold(true)
	detailStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFD080")).Bold(true)
)

type model struct {
	items      []notification
	readSet    map[string]bool
	cursor     int
	width      int
	height     int
	viewport   viewport.Model
	showHelp   bool
	showRead   bool
	err        error
	watcher    *fsnotify.Watcher
	lastReload time.Time
	status     string

	rank     *ranker
	byTime   bool // s: newest first instead of by importance
	confirmD bool // D asked once
}

// selected is the notification under the cursor.
func (m *model) selected() (notification, bool) {
	if v := m.visible(); m.cursor >= 0 && m.cursor < len(v) {
		return v[m.cursor], true
	}
	return notification{}, false
}

// setRead marks one notification read or unread and saves the overlay,
// keeping the cursor in range when a read one drops out of the list.
func (m *model) setRead(uuid string, read bool) {
	if read {
		m.readSet[uuid] = true
	} else {
		delete(m.readSet, uuid)
	}
	for i := range m.items {
		if m.items[i].UUID == uuid {
			m.items[i].Read = read
			break
		}
	}
	saveReadSet(m.readSet)
	if !m.showRead && read && m.cursor >= len(m.visible()) && m.cursor > 0 {
		m.cursor--
	}
}

// visible returns the items actually navigable/shown: everything when
// showRead is on, otherwise unread-only (the default).
// Unless byTime, the most important come first, faded by age so stale
// notifications sink (ties stay newest first).
func (m model) visible() []notification {
	out := make([]notification, 0, len(m.items))
	for _, n := range m.items {
		if m.showRead || !n.Read {
			out = append(out, n)
		}
	}
	if !m.byTime && m.rank != nil {
		score := make(map[string]float64, len(out))
		now := time.Now()
		for _, n := range out {
			score[n.UUID] = m.rank.SortKey(n, now)
		}
		sort.SliceStable(out, func(i, j int) bool { return score[out[i].UUID] > score[out[j].UUID] })
	}
	return out
}

func initialModel() model {
	readSet := loadReadSet()
	items, err := loadUnread()
	if err == nil {
		applyReadStatus(items, readSet)
	}

	var watcher *fsnotify.Watcher
	if path, perr := dbPath(); perr == nil {
		if w, werr := fsnotify.NewWatcher(); werr == nil {
			if werr := w.Add(filepath.Dir(path)); werr == nil {
				watcher = w
			} else {
				w.Close()
			}
		}
	}

	return model{items: items, err: err, readSet: readSet, watcher: watcher, lastReload: time.Now(),
		rank: loadRanker(rankPath())}
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{tickCmd()}
	if m.watcher != nil {
		cmds = append(cmds, watchCmd(m.watcher))
	}
	return tea.Batch(cmds...)
}

type reloadMsg struct {
	items []notification
	err   error
}

type watchMsg struct{}
type watchErrMsg struct{ err error }
type tickMsg time.Time

func (m model) reloadCmd() tea.Cmd {
	readSet := m.readSet
	return func() tea.Msg {
		items, err := loadUnread()
		if err == nil {
			applyReadStatus(items, readSet)
		}
		return reloadMsg{items: items, err: err}
	}
}

func watchCmd(w *fsnotify.Watcher) tea.Cmd {
	return func() tea.Msg {
		select {
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			_ = ev
			return watchMsg{}
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			return watchErrMsg{err: err}
		}
	}
}

func tickCmd() tea.Cmd {
	return tea.Tick(3*time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// resolveCursor keeps the same notification selected across a reload (by
// UUID) instead of snapping back to a raw index, which is what made the
// list feel like it jumped around while scrolling during a live refresh.
func resolveCursor(items []notification, prevUUID string, prevCursor int) int {
	if prevUUID != "" {
		for i, n := range items {
			if n.UUID == prevUUID {
				return i
			}
		}
	}
	if prevCursor >= len(items) {
		if len(items) == 0 {
			return 0
		}
		return len(items) - 1
	}
	return prevCursor
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case reloadMsg:
		var selectedUUID string
		if visible := m.visible(); m.cursor < len(visible) {
			selectedUUID = visible[m.cursor].UUID
		}
		m.items = msg.items
		m.err = msg.err
		if m.cursor == 0 {
			// Sitting on the top row means "watching the newest": stay on top
			// so new arrivals get selected instead of pushing the cursor down.
			return m, nil
		}
		m.cursor = resolveCursor(m.visible(), selectedUUID, m.cursor)
		return m, nil
	case watchMsg:
		cmds := []tea.Cmd{watchCmd(m.watcher)}
		if time.Since(m.lastReload) > 500*time.Millisecond {
			cmds = append(cmds, m.reloadCmd())
			m.lastReload = time.Now()
		}
		return m, tea.Batch(cmds...)
	case watchErrMsg:
		return m, watchCmd(m.watcher)
	case tickMsg:
		m.lastReload = time.Now()
		return m, tea.Batch(m.reloadCmd(), tickCmd())
	case statusMsg:
		m.status = string(msg)
		return m, nil
	case tea.KeyMsg:
		m.status = ""
		if msg.String() != "D" {
			m.confirmD = false
		}
		switch {
		case key.Matches(msg, key.NewBinding(key.WithKeys("q", "ctrl+c"))):
			return m, tea.Quit
		case key.Matches(msg, key.NewBinding(key.WithKeys("r"))):
			return m, m.reloadCmd()
		case key.Matches(msg, key.NewBinding(key.WithKeys("1", "2", "3", "4", "5", "+", "=", "-"))):
			level := map[string]int{"+": rankCritical, "=": rankCritical, "-": rankNoise}[msg.String()]
			if level == 0 {
				level = int(msg.String()[0] - '0')
			}
			m.rankSelected(level)
			return m, nil
		case key.Matches(msg, key.NewBinding(key.WithKeys("D"))):
			m.dismissLow()
			return m, nil
		case key.Matches(msg, key.NewBinding(key.WithKeys("s"))):
			// A new order is a new list: start at its top rather than chasing
			// the old selection to wherever it landed (often off the bottom).
			m.byTime = !m.byTime
			m.cursor = 0
			return m, nil
		case key.Matches(msg, key.NewBinding(key.WithKeys("e", "enter"))):
			if n, ok := m.selected(); ok {
				m.setRead(n.UUID, !m.readSet[n.UUID])
			}
			return m, nil
		case key.Matches(msg, key.NewBinding(key.WithKeys("A"))):
			for i := range m.items {
				m.readSet[m.items[i].UUID] = true
				m.items[i].Read = true
			}
			saveReadSet(m.readSet)
			m.cursor = 0
			return m, nil
		case key.Matches(msg, key.NewBinding(key.WithKeys("a"))):
			var selectedUUID string
			if visible := m.visible(); m.cursor < len(visible) {
				selectedUUID = visible[m.cursor].UUID
			}
			m.showRead = !m.showRead
			m.cursor = resolveCursor(m.visible(), selectedUUID, m.cursor)
			return m, nil
		case key.Matches(msg, key.NewBinding(key.WithKeys("x"))):
			if visible := m.visible(); m.cursor < len(visible) {
				return m, muteSourceCmd(visible[m.cursor])
			}
			return m, nil
		case key.Matches(msg, key.NewBinding(key.WithKeys("X"))):
			if visible := m.visible(); m.cursor < len(visible) {
				return m, systemSettingsCmd(visible[m.cursor])
			}
			return m, nil
		case key.Matches(msg, key.NewBinding(key.WithKeys("up", "k"))):
			if m.cursor > 0 {
				m.cursor--
			}
		case key.Matches(msg, key.NewBinding(key.WithKeys("down", "j"))):
			if m.cursor < len(m.visible())-1 {
				m.cursor++
			}
		case key.Matches(msg, key.NewBinding(key.WithKeys("?"))):
			m.showHelp = !m.showHelp
		}
	case tea.MouseMsg:
		switch msg.Type {
		case tea.MouseWheelUp:
			if m.cursor > 0 {
				m.cursor--
			}
		case tea.MouseWheelDown:
			if m.cursor < len(m.visible())-1 {
				m.cursor++
			}
		}
	}
	return m, nil
}

func (m model) View() string {
	var b strings.Builder

	unreadCount := 0
	for _, n := range m.items {
		if !n.Read {
			unreadCount++
		}
	}
	state := "read hidden"
	if m.showRead {
		state = "showing all"
	}
	if m.byTime {
		state += ", newest first"
	} else {
		state += ", by importance"
	}
	header := fmt.Sprintf(" macOS Notifications — %d unread / %d total (%s) ", unreadCount, len(m.items), state)
	b.WriteString(titleStyle.Render(header))
	b.WriteString("\n\n")

	if m.err != nil {
		b.WriteString(errStyle.Render("Error: " + m.err.Error()))
		b.WriteString("\n")
		b.WriteString(dimStyle.Render("Hint: grant Full Disk Access to this terminal app in System Settings > Privacy & Security."))
		b.WriteString("\n")
		return b.String()
	}

	visible := m.visible()

	if len(visible) == 0 {
		if len(m.items) == 0 {
			b.WriteString(dimStyle.Render("No notifications. 🎉"))
		} else {
			b.WriteString(dimStyle.Render("No unread notifications. Press 'a' to show read ones."))
		}
		b.WriteString("\n")
	}

	contentHeight := m.height - 4
	if contentHeight < 5 {
		contentHeight = 10
	}

	leftWidth := (m.width * 3) / 5
	if leftWidth < 20 {
		leftWidth = 20
	}
	rightWidth := m.width - leftWidth - 3
	if rightWidth < 15 {
		rightWidth = 15
	}

	cursor := m.cursor
	if cursor >= len(visible) {
		cursor = len(visible) - 1
	}

	start := 0
	if cursor >= contentHeight {
		start = cursor - contentHeight + 1
	}
	end := min(start+contentHeight, len(visible))

	var left strings.Builder
	for i := start; i < end; i++ {
		n := visible[i]
		line := compactLine(n)
		tag, plainTag, w := m.rankTag(n), m.rankTagPlain(n), leftWidth-4-rankTagWidth
		if i == cursor {
			left.WriteString(selectedStyle.Render("▸ " + plainTag + truncate(line, w+2)))
		} else {
			left.WriteString("  " + tag)
			if n.Read {
				left.WriteString(readStyle.Render(truncate(line, w)))
			} else {
				left.WriteString(coloredLine(n, w))
			}
		}
		if i < end-1 {
			left.WriteString("\n")
		}
	}

	var rb strings.Builder
	if cursor >= 0 {
		n := visible[cursor]
		rb.WriteString(sourceStyle.Render(n.App))
		rb.WriteString("\n")
		rb.WriteString(dateStyle.Render(n.Date.Local().Format("Mon Jan 02 2006 15:04:05")))
		rb.WriteString("\n")
		rb.WriteString(m.rankLine(n))
		rb.WriteString("\n\n")
		rb.WriteString(detailStyle.Render(n.Title))
		rb.WriteString("\n")
		if n.Subtitle != "" {
			rb.WriteString(dimStyle.Render(n.Subtitle))
			rb.WriteString("\n")
		}
		rb.WriteString("\n")
		rb.WriteString(n.Body)
	} else {
		rb.WriteString(dimStyle.Render("No notification selected"))
	}

	// Wrap exactly once at rightWidth, then only add border/padding (no
	// further Width()) — re-wrapping already-wrapped text can shift wide
	// (CJK) characters onto an extra line, growing the frame by one row and
	// desyncing bubbletea's incremental repaint, which was eating the header.
	wrapped := lipgloss.NewStyle().Width(rightWidth).Render(rb.String())
	rightPanel := panelBorderStyle.Render(padToHeight(wrapped, contentHeight))

	b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, left.String(), rightPanel))
	b.WriteString("\n\n")
	// A status line replaces (not adds to) the footer so the frame height
	// never changes; it clears on the next key press.
	if m.status != "" {
		b.WriteString(detailStyle.Render(truncate(m.status, max(m.width, 20))))
	} else {
		help := "↑/k ↓/j move  1-5 rank critical…noise (4/5 read)  D read all low  s sort  e/enter read  A all read  a show read  x/X mute  r refresh  q quit"
		b.WriteString(helpStyle.Render(truncate(help, max(m.width, 20))))
	}
	return b.String()
}

// compactLine is the single-line summary shown for every row in the list.
func compactLine(n notification) string {
	line := fmt.Sprintf("%s  %-18s %s", n.Date.Local().Format("Jan 02 15:04"), truncate(n.App, 18), n.Title)
	if n.Subtitle != "" {
		line += " — " + n.Subtitle
	}
	return line
}

const (
	dateColWidth   = 12 // "Jan 02 15:04"
	sourceColWidth = 18
)

// coloredLine renders an unread row like compactLine, but with each column
// (date, source, detail) in its own color. width is the total budget for the
// row; the detail column gets whatever is left.
func coloredLine(n notification, width int) string {
	date := n.Date.Local().Format("Jan 02 15:04")
	source := fmt.Sprintf("%-*s", sourceColWidth, truncate(n.App, sourceColWidth))
	detail := n.Title
	if n.Subtitle != "" {
		detail += " — " + n.Subtitle
	}
	detailWidth := width - dateColWidth - 2 - sourceColWidth - 1
	if detailWidth < 1 {
		return unreadStyle.Render(truncate(compactLine(n), width))
	}
	detail = truncate(detail, detailWidth)
	return dateStyle.Render(date) + "  " +
		sourceStyle.Render(source) + " " +
		detailStyle.Render(detail)
}

// padToHeight pins a rendered block to exactly n lines (padding with blanks
// or truncating), so the right-hand detail panel's border always spans the
// full list height regardless of how long the selected notification's body is.
func padToHeight(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	for len(lines) < n {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

func truncate(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}

func main() {
	plainList := flag.Bool("list", false, "print unread notifications as plain text and exit (no TUI)")
	flag.Parse()

	if *plainList {
		readSet := loadReadSet()
		items, err := loadUnread()
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		applyReadStatus(items, readSet)
		for _, n := range items {
			status := "UNREAD"
			if n.Read {
				status = "READ"
			}
			fmt.Printf("%s\t%s\t%s\t%s\t%s\t%s\n", status, n.Date.Local().Format(time.RFC3339), n.App, n.Title, n.Subtitle, n.Body)
		}
		return
	}

	m := initialModel()
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if m.watcher != nil {
		m.watcher.Close()
	}
}
