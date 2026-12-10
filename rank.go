package main

// Importance, learned from your ranks: 1 critical, 2 high, 3 normal,
// 4 low, 5 noise. A rank
// counts for three levels of a notification, from general to specific:
// its app, its kind (the title's first word: "⏳", "code", "file") and
// its title pattern (the title's first part, digits as #: one chat, one
// Claude session, "file moved"). A notification's score starts at 0.5
// and each level with ranks pulls it toward that level's average
// (critical 1, high 0.75, normal 0.5, low 0.25, noise 0), so the most specific evidence wins while one rank
// never decides alone.

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// smooth is how many ranks a level needs to outweigh the level above.
const smooth = 2.0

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

// Rank levels, numbered like priorities (the keys 1-5).
const (
	rankCritical = 1
	rankHigh     = 2
	rankNormal   = 3
	rankLow      = 4
	rankNoise    = 5
	numRanks     = 5
)

var rankNames = [numRanks + 1]string{"", "critical", "high", "normal", "low", "noise"}

// rankValue is what a level counts as in a score: critical 1 down to
// noise 0, in even steps.
func rankValue(level int) float64 { return float64(numRanks-level) / (numRanks - 1) }

// bandOf is the level a score is closest to.
func bandOf(p float64) int {
	return min(max(1+int((1-p)*(numRanks-1)+0.5), 1), numRanks)
}

type vote struct {
	features
	Level int   `json:"level"` // rankCritical .. rankNoise
	Scale int   `json:"scale,omitempty"`
	At    int64 `json:"at"`
}

// tally counts the ranks given at one key, by level.
type tally [numRanks + 1]int

func (t *tally) n() (n int) {
	for _, c := range t[1:] {
		n += c
	}
	return n
}

func (t *tally) sum() (s float64) {
	for l, c := range t {
		if l > 0 {
			s += float64(c) * rankValue(l)
		}
	}
	return s
}

// avgLevel is the mean level ranked (1 critical .. 5 noise).
func (t *tally) avgLevel() float64 {
	s := 0
	for l, c := range t {
		s += l * c
	}
	return float64(s) / float64(t.n())
}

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
	for id, v := range r.votes { // ranks from the 3-level scale (1/2/3)
		if v.Scale == 0 {
			v.Level, v.Scale = []int{0, rankCritical, rankNormal, rankNoise}[min(max(v.Level, 1), 3)], numRanks
			r.votes[id] = v
		}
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
			t[min(max(v.Level, 1), numRanks)]++
		}
	}
}

// Rank records level for n; the same level again takes it back.
func (r *ranker) Rank(n notification, level int) {
	if old, ok := r.votes[n.UUID]; ok && old.Level == level {
		delete(r.votes, n.UUID)
	} else {
		r.votes[n.UUID] = vote{features: featuresOf(n), Level: level, Scale: numRanks, At: time.Now().Unix()}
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
	// An app's ranks alone sort but never move a notification out of
	// normal: one app (terminal-notifier) relays many unrelated senders.
	if !specific {
		half := 0.5 / (numRanks - 1) * 0.99
		p = min(max(p, 0.5-half), 0.5+half)
	}
	return p, ev
}

// sortHalfLife is how long it takes a notification's weight in the
// importance order to halve, so stale items sink below fresh ones.
const sortHalfLife = 24 * time.Hour

// SortKey is n's importance faded by its age at now: it orders the list,
// while Score alone still sets the displayed level. Future-dated
// notifications (calendar invites) count as brand new.
func (r *ranker) SortKey(n notification, now time.Time) float64 {
	p, _ := r.Score(n)
	age := max(now.Sub(n.Date), 0)
	return p * math.Exp2(-float64(age)/float64(sortHalfLife))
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
			parts = append(parts, fmt.Sprintf("%s ranked %d× avg %.1f", names[i], t.n(), t.avgLevel()))
		}
	}
	return strings.Join(parts, " · ")
}
