package timeline

import (
	"testing"
	"time"

	"github.com/sajal/corpus/internal/store"
)

func mustParse(t *testing.T, s string) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

func newTL(t *testing.T) *Timeline {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tl, err := New(st, "Asia/Bangkok")
	if err != nil {
		t.Fatal(err)
	}
	return tl
}

func TestFallbackWhenEmpty(t *testing.T) {
	tl := newTL(t)
	_, name, err := tl.ZoneAt(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if name != "Asia/Bangkok" {
		t.Errorf("got %s, want fallback Asia/Bangkok", name)
	}
}

func TestZoneAtRespectsTimelineOrder(t *testing.T) {
	tl := newTL(t)

	// Appended out of order: backfill is normal.
	if err := tl.Set("Europe/Berlin", mustParse(t, "2026-07-03T20:15:00Z")); err != nil {
		t.Fatal(err)
	}
	if err := tl.Set("Asia/Bangkok", mustParse(t, "2026-06-01T00:00:00Z")); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		at   string
		want string
	}{
		{"2026-05-01T00:00:00Z", "Asia/Bangkok"}, // before all records -> fallback
		{"2026-06-15T00:00:00Z", "Asia/Bangkok"},
		{"2026-07-03T20:15:00Z", "Europe/Berlin"}, // boundary is inclusive
		{"2026-07-04T08:00:00Z", "Europe/Berlin"},
	}
	for _, c := range cases {
		_, name, err := tl.ZoneAt(mustParse(t, c.at))
		if err != nil {
			t.Fatal(err)
		}
		if name != c.want {
			t.Errorf("ZoneAt(%s) = %s, want %s", c.at, name, c.want)
		}
	}
}

func TestSetSameInstantOverrides(t *testing.T) {
	tl := newTL(t)
	eff := mustParse(t, "2026-07-03T20:15:00Z")
	if err := tl.Set("Europe/Berlin", eff); err != nil {
		t.Fatal(err)
	}
	if err := tl.Set("Europe/Paris", eff); err != nil {
		t.Fatal(err)
	}

	changes, err := tl.Changes()
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 {
		t.Fatalf("got %d changes, want 1 (same-instant set should override)", len(changes))
	}
	if changes[0].TZ != "Europe/Paris" {
		t.Errorf("got %s, want Europe/Paris", changes[0].TZ)
	}
}

func TestSetRejectsBadZone(t *testing.T) {
	tl := newTL(t)
	if err := tl.Set("Mars/Olympus_Mons", time.Now()); err == nil {
		t.Error("Set accepted an unknown timezone")
	}
}
