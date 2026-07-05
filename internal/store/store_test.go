package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sajal/corpus/internal/core"
)

func rec(ts string, id string, data string) core.Record {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		panic(err)
	}
	return core.Record{TS: t, ID: id, Data: json.RawMessage(data)}
}

func TestAppendScanRoundtrip(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	recs := []core.Record{
		rec("2026-07-05T01:00:00Z", "a", `{"v":1}`),
		rec("2026-07-04T23:30:00Z", "b", `{"v":2}`), // previous UTC day
		rec("2026-07-05T02:00:00Z", "c", `{"v":3}`),
	}
	if err := st.Append("test", "s1", recs); err != nil {
		t.Fatal(err)
	}

	got, err := st.Scan("test", "s1", time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d records, want 3", len(got))
	}
	// Sorted by TS regardless of append order.
	if got[0].ID != "b" || got[1].ID != "a" || got[2].ID != "c" {
		t.Errorf("wrong order: %s %s %s", got[0].ID, got[1].ID, got[2].ID)
	}
}

func TestPartitioningByUTCDay(t *testing.T) {
	dir := t.TempDir()
	st, _ := Open(dir)

	if err := st.Append("test", "s1", []core.Record{
		rec("2026-07-04T23:30:00Z", "b", `{}`),
		rec("2026-07-05T01:00:00Z", "a", `{}`),
	}); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		"test/s1/2026/2026-07-04.ndjson",
		"test/s1/2026/2026-07-05.ndjson",
	} {
		if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
			t.Errorf("expected file %s: %v", want, err)
		}
	}
}

func TestDedupLastWins(t *testing.T) {
	st, _ := Open(t.TempDir())

	st.Append("test", "s1", []core.Record{rec("2026-07-05T01:00:00Z", "x", `{"v":1}`)})
	st.Append("test", "s1", []core.Record{rec("2026-07-05T01:00:00Z", "x", `{"v":2}`)})

	got, err := st.Scan("test", "s1", time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d records, want 1 after dedup", len(got))
	}
	if string(got[0].Data) != `{"v":2}` {
		t.Errorf("got %s, want last-appended to win", got[0].Data)
	}
}

func TestScanRange(t *testing.T) {
	st, _ := Open(t.TempDir())

	st.Append("test", "s1", []core.Record{
		rec("2026-07-03T12:00:00Z", "a", `{}`),
		rec("2026-07-04T12:00:00Z", "b", `{}`),
		rec("2026-07-05T12:00:00Z", "c", `{}`),
	})

	from, _ := time.Parse(time.RFC3339, "2026-07-04T00:00:00Z")
	to, _ := time.Parse(time.RFC3339, "2026-07-05T00:00:00Z")
	got, err := st.Scan("test", "s1", from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("got %v, want just b", got)
	}
}

func TestScanEmptyStream(t *testing.T) {
	st, _ := Open(t.TempDir())
	got, err := st.Scan("nosuch", "stream", time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("got %d records from empty stream", len(got))
	}
}

func TestNameValidation(t *testing.T) {
	st, _ := Open(t.TempDir())
	bad := []string{"", "../etc", "UPPER", "_state", "a/b", ".hidden"}
	for _, name := range bad {
		if err := st.Append(name, "s", []core.Record{rec("2026-07-05T01:00:00Z", "", `{}`)}); err == nil {
			t.Errorf("Append accepted bad source name %q", name)
		}
		if _, err := st.Scan("src", name, time.Time{}, time.Time{}); err == nil {
			t.Errorf("Scan accepted bad stream name %q", name)
		}
	}
}
