// Package timeline implements the timezone timeline: the built-in
// corpus/timezone stream that records which local timezone is in effect
// from a given instant. Storage stays UTC; "local" is resolved at query
// time through this timeline.
package timeline

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/sajal/corpus/internal/core"
	"github.com/sajal/corpus/internal/store"
)

const (
	Source = "corpus"
	Stream = "timezone"
)

// Change is one entry in the timeline: from TS onward, local time is TZ.
type Change struct {
	TS  time.Time
	TZ  string
	Loc *time.Location
}

type record struct {
	TZ string `json:"tz"`
}

type Timeline struct {
	store        *store.Store
	fallbackName string
	fallback     *time.Location
}

func New(st *store.Store, fallbackTZ string) (*Timeline, error) {
	loc, err := time.LoadLocation(fallbackTZ)
	if err != nil {
		return nil, fmt.Errorf("fallback timezone: %w", err)
	}
	return &Timeline{store: st, fallbackName: fallbackTZ, fallback: loc}, nil
}

// Set records that local time is tz from effective onward. The record ID is
// derived from the effective instant, so setting the same instant twice
// overrides rather than duplicates.
func (t *Timeline) Set(tz string, effective time.Time) error {
	if _, err := time.LoadLocation(tz); err != nil {
		return fmt.Errorf("unknown timezone %q: %w", tz, err)
	}
	if effective.IsZero() {
		return fmt.Errorf("effective time is required")
	}
	data, err := json.Marshal(record{TZ: tz})
	if err != nil {
		return err
	}
	rec := core.Record{
		TS:   effective.UTC(),
		ID:   fmt.Sprintf("%s:%s:%d", Source, Stream, effective.UTC().Unix()),
		Data: data,
	}
	return t.store.Append(Source, Stream, []core.Record{rec})
}

// Changes returns the full timeline sorted by effective instant. Records
// with an unknown timezone name are skipped (they may come from a newer
// tzdata than this build; better to fall through than to fail every query).
func (t *Timeline) Changes() ([]Change, error) {
	recs, err := t.store.Scan(Source, Stream, time.Time{}, time.Time{})
	if err != nil {
		return nil, err
	}
	changes := make([]Change, 0, len(recs))
	for _, r := range recs {
		var body record
		if err := json.Unmarshal(r.Data, &body); err != nil || body.TZ == "" {
			continue
		}
		loc, err := time.LoadLocation(body.TZ)
		if err != nil {
			continue
		}
		changes = append(changes, Change{TS: r.TS, TZ: body.TZ, Loc: loc})
	}
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].TS.Before(changes[j].TS) })
	return changes, nil
}

// ZoneAt returns the timezone in effect at the given instant: the latest
// change at or before it, or the configured fallback if there is none.
func (t *Timeline) ZoneAt(at time.Time) (*time.Location, string, error) {
	changes, err := t.Changes()
	if err != nil {
		return nil, "", err
	}
	loc, name := t.fallback, t.fallbackName
	for _, c := range changes {
		if c.TS.After(at) {
			break
		}
		loc, name = c.Loc, c.TZ
	}
	return loc, name, nil
}

// Now returns the current local time and the name of the zone in effect.
func (t *Timeline) Now() (time.Time, string, error) {
	now := time.Now()
	loc, name, err := t.ZoneAt(now)
	if err != nil {
		return time.Time{}, "", err
	}
	return now.In(loc), name, nil
}
