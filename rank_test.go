package main

import (
	"os"
	"testing"
	"time"
)

func TestFeatures(t *testing.T) {
	for _, tc := range []struct {
		title string
		want  features
	}{
		{"⏳ mailsync — mailsync · tab: env · cwk", features{"x", "⏳", "⏳ mailsync"}},
		{"Code 7855 · botoksgonzales — AliExpress", features{"x", "code", "code #"}},
		{"File moved", features{"x", "file", "file moved"}},
		{"Azan", features{"x", "", "azan"}},
	} {
		if got := featuresOf(notification{App: "x", Title: tc.title}); got != tc.want {
			t.Errorf("%q: %+v, want %+v", tc.title, got, tc.want)
		}
	}
}

func TestRankLearns(t *testing.T) {
	r := loadRanker(t.TempDir() + "/r.json")
	n := func(id, app, title string) notification { return notification{UUID: id, App: app, Title: title} }

	fresh := n("z", "hazel", "File moved")
	if p, ev := r.Score(fresh); p != 0.5 || ev != 0 {
		t.Fatalf("no votes: %v %d", p, ev)
	}
	// Two "file moved" voted down: a third scores low.
	r.Rank(n("a", "hazel", "File moved"), rankNoise)
	r.Rank(n("b", "hazel", "File moved"), rankNoise)
	if p, _ := r.Score(fresh); bandOf(p) < rankLow {
		t.Errorf("after 2 noise: %v, want low or noise", p)
	}
	// The same app's failure, voted up, outranks the moves; a new failure
	// learns from its own title over the app's downs.
	r.Rank(n("c", "hazel", "Automator workflow failed"), rankCritical)
	r.Rank(n("d", "hazel", "Automator workflow failed"), rankCritical)
	fail, _ := r.Score(n("e", "hazel", "Automator workflow failed"))
	move, _ := r.Score(fresh)
	if fail <= 0.5 || fail <= move {
		t.Errorf("failure %v should beat move %v and 0.5", fail, move)
	}
	// Downs on one sender of a relay app never make another low.
	for _, id := range []string{"p1", "p2", "p3", "p4", "p5"} {
		r.Rank(n(id, "relay", "⏳ session"), rankNoise)
	}
	if p, _ := r.Score(n("q", "relay", "Sentry alert")); bandOf(p) != rankNormal {
		t.Errorf("unranked sender on a noisy app: %v, want normal", p)
	}
	// Normal ranks pull toward the middle: a sender ranked normal twice
	// sits between high and low.
	r.Rank(n("m1", "hazel", "Rule ran"), rankNormal)
	r.Rank(n("m2", "hazel", "Rule ran"), rankNormal)
	if p, _ := r.Score(n("m3", "hazel", "Rule ran")); bandOf(p) != rankNormal {
		t.Errorf("normal-ranked sender: %v, want normal", p)
	}
	// Same rank again takes it back.
	r.Rank(n("a", "hazel", "File moved"), rankNoise)
	if r.MyRank(n("a", "", "")) != 0 {
		t.Errorf("rank not undone")
	}
	// Votes survive a reload.
	if r2 := loadRanker(r.path); len(r2.votes) != 10 {
		t.Errorf("reloaded %d votes, want 10", len(r2.votes))
	}
}

func TestBands(t *testing.T) {
	for l := 1; l <= numRanks; l++ {
		if b := bandOf(rankValue(l)); b != l {
			t.Errorf("bandOf(rankValue(%d)) = %d", l, b)
		}
	}
}

func TestMigrate3Level(t *testing.T) {
	path := t.TempDir() + "/r.json"
	os.WriteFile(path, []byte(`{"a":{"App":"x","Title":"t","level":1},"b":{"App":"x","Title":"t","level":2},"c":{"App":"x","Title":"t","level":3}}`), 0o600)
	r := loadRanker(path)
	if r.votes["a"].Level != rankCritical || r.votes["b"].Level != rankNormal || r.votes["c"].Level != rankNoise {
		t.Errorf("migrated: %+v", r.votes)
	}
	r.save()
	if r2 := loadRanker(path); r2.votes["c"].Level != rankNoise { // not migrated twice
		t.Errorf("re-migrated: %+v", r2.votes["c"])
	}
}

func TestSortKeyFadesWithAge(t *testing.T) {
	r := loadRanker(t.TempDir() + "/r.json")
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.Local)
	old := notification{UUID: "old", App: "yabai", Title: "yabai", Date: now.Add(-72 * time.Hour)}
	fresh := notification{UUID: "new", App: "firefox", Title: "Pipeline running", Date: now.Add(-time.Hour)}
	r.Rank(old, rankHigh)
	if r.SortKey(old, now) >= r.SortKey(fresh, now) {
		t.Errorf("3-day-old high (%.3f) should sort below 1h-old normal (%.3f)", r.SortKey(old, now), r.SortKey(fresh, now))
	}
	future := notification{UUID: "cal", App: "ical", Title: "MTG", Date: now.Add(3 * time.Hour)}
	if p, _ := r.Score(future); r.SortKey(future, now) != p {
		t.Errorf("future-dated item should not be boosted or faded")
	}
}
