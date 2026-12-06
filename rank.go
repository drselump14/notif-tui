package main

// Importance, learned from your ranks: 1 high, 2 normal, 3 low. A rank
// counts for three levels of a notification, from general to specific:
// its app, its kind (the title's first word: "⏳", "code", "file") and
// its title pattern (the title's first part, digits as #: one chat, one
// Claude session, "file moved"). A notification's score starts at 0.5
// and each level with ranks pulls it toward that level's average (high 1,
// normal 0.5, low 0), so the most specific evidence wins while one rank
// never decides alone.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Score bands.
const (
	scoreHigh = 0.7
	scoreLow  = 0.3
	// smooth is how many votes a level needs to outweigh the level above.
	smooth = 2.0
)

var digits = regexp.MustCompile(`\d+`)

// features are the keys a rank counts for and a score is read from,
// general to specific.
type features struct {
	App, Kind, Title string
}

func featuresOf(n notification) features {
	app := bundleID(n.App)
	t := strings.ToLower(n.Title)
	for _, sep := range []string{" — ", " · ", " | ", ": ", " - "} {
		if i := strings.Index(t, sep); i > 0 {
			t = t[:i]
		}
	}
	t = strings.Join(strings.Fields(digits.ReplaceAllString(t, "#")), " ")
	if r := []rune(t); len(r) > 40 {
		t = string(r[:40])
	}
	kind := ""
	if f := strings.Fields(t); len(f) > 1 {
		kind = f[0] // a one-word title is its own kind: no separate level
	}
	return features{App: app, Kind: kind, Title: t}
}

func (f features) keys() []string {
	ks := []string{"app\x00" + f.App}
	if f.Kind != "" {
		ks = append(ks, "kind\x00"+f.App+"\x00"+f.Kind)
	}
	return append(ks, "title\x00"+f.App+"\x00"+f.Title)
}

// Rank levels, numbered like priorities (the keys 1, 2, 3).
const (
	rankHigh   = 1
	rankNormal = 2
	rankLow    = 3
)

// rankValue is what a level counts as in a score.
func rankValue(level int) float64 {
	switch level {
	case rankHigh:
		return 1
	case rankNormal:
		return 0.5
	}
	return 0
}

type vote struct {
	features
	Level int   `json:"level"` // rankHigh, rankNormal or rankLow
	At    int64 `json:"at"`
}

// tally counts the ranks given at one key, by level.
type tally struct{ high, normal, low int }

func (t *tally) n() int { return t.high + t.normal + t.low }

func (t *tally) sum() float64 { return float64(t.high) + 0.5*float64(t.normal) }

// ranker keeps the votes by notification UUID in ~/.notif-tui/ranks.json
// and the counts per key they add up to.
type ranker struct {
	path   string
	votes  map[string]vote
	counts map[string]*tally
}

func rankPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".notif-tui", "ranks.json")
}

func loadRanker(path string) *ranker {
	r := &ranker{path: path, votes: map[string]vote{}}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &r.votes)
	}
	r.recount()
	return r
}

func (r *ranker) recount() {
	r.counts = map[string]*tally{}
	for _, v := range r.votes {
		for _, k := range v.keys() {
			t := r.counts[k]
			if t == nil {
				t = &tally{}
				r.counts[k] = t
			}
			switch v.Level {
			case rankHigh:
				t.high++
			case rankNormal:
				t.normal++
			default:
				t.low++
			}
		}
	}
}

// Rank records level for n; the same level again takes it back.
func (r *ranker) Rank(n notification, level int) {
	if old, ok := r.votes[n.UUID]; ok && old.Level == level {
		delete(r.votes, n.UUID)
	} else {
		r.votes[n.UUID] = vote{features: featuresOf(n), Level: level, At: time.Now().Unix()}
	}
	r.recount()
	r.save()
}

// MyRank is the level given to n itself (0: none).
func (r *ranker) MyRank(n notification) int { return r.votes[n.UUID].Level }

func (r *ranker) save() {
	if r.path == "" {
		return
	}
	b, err := json.Marshal(r.votes)
	if err != nil || os.MkdirAll(filepath.Dir(r.path), 0o700) != nil {
		return
	}
	tmp := r.path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, r.path)
	}
}

// Score is n's learned importance (0..1) and how many votes it rests on.
func (r *ranker) Score(n notification) (float64, int) {
	if l := r.votes[n.UUID].Level; l != 0 { // ranked itself: that's the answer
		return rankValue(l), 1
	}
	p, ev, specific := 0.5, 0, false
	for i, k := range featuresOf(n).keys() {
		if t := r.counts[k]; t != nil {
			p = (t.sum() + smooth*p) / (float64(t.n()) + smooth)
			ev += t.n()
			specific = specific || i > 0
		}
	}
	// An app's ranks alone sort but never make a notification high or
	// low: one app (terminal-notifier) can carry many unrelated senders.
	if !specific {
		p = min(max(p, scoreLow+0.01), scoreHigh-0.01)
	}
	return p, ev
}

// Explain says what n's score was learned from, for the detail panel.
func (r *ranker) Explain(n notification) string {
	f := featuresOf(n)
	names := []string{"app " + f.App}
	if f.Kind != "" {
		names = append(names, "kind "+f.Kind)
	}
	names = append(names, "title "+f.Title)
	var parts []string
	for i, k := range f.keys() {
		if t := r.counts[k]; t != nil {
			parts = append(parts, fmt.Sprintf("%s %d▲ %d■ %d▼", names[i], t.high, t.normal, t.low))
		}
	}
	return strings.Join(parts, " · ")
}
