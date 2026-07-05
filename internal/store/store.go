// Package store implements the flat-file storage engine: append-only NDJSON
// records partitioned per stream, per UTC day, laid out as
// <root>/<source>/<stream>/<YYYY>/<YYYY-MM-DD>.ndjson.
package store

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sajal/corpus/internal/core"
)

var (
	nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	fileRe = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})\.ndjson$`)
)

const dayFormat = "2006-01-02"

type Store struct {
	root string

	mu      sync.Mutex
	streams map[string]*sync.Mutex // per-stream append serialization
}

func Open(root string) (*Store, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("opening store: %w", err)
	}
	return &Store{root: root, streams: make(map[string]*sync.Mutex)}, nil
}

func validateName(kind, name string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("invalid %s name %q", kind, name)
	}
	return nil
}

func (s *Store) streamLock(source, stream string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := source + "/" + stream
	l, ok := s.streams[key]
	if !ok {
		l = &sync.Mutex{}
		s.streams[key] = l
	}
	return l
}

// Append writes records to the files matching their event date (UTC).
// Backfill is normal: records for past days land in those days' files.
func (s *Store) Append(source, stream string, recs []core.Record) error {
	if err := validateName("source", source); err != nil {
		return err
	}
	if err := validateName("stream", stream); err != nil {
		return err
	}

	// Group lines by day file, preserving input order within each day.
	byDay := make(map[string][]byte)
	var days []string
	for i, r := range recs {
		if r.TS.IsZero() {
			return fmt.Errorf("record %d: ts is required", i)
		}
		if len(r.Data) == 0 {
			return fmt.Errorf("record %d: data is required", i)
		}
		r.TS = r.TS.UTC()
		line, err := json.Marshal(r)
		if err != nil {
			return fmt.Errorf("record %d: %w", i, err)
		}
		day := r.TS.Format(dayFormat)
		if _, ok := byDay[day]; !ok {
			days = append(days, day)
		}
		byDay[day] = append(append(byDay[day], line...), '\n')
	}

	lock := s.streamLock(source, stream)
	lock.Lock()
	defer lock.Unlock()

	sort.Strings(days)
	for _, day := range days {
		path := filepath.Join(s.root, source, stream, day[:4], day+".ndjson")
		if err := appendFile(path, byDay[day]); err != nil {
			return fmt.Errorf("appending %s/%s %s: %w", source, stream, day, err)
		}
	}
	return nil
}

func appendFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Scan returns records in [from, to) sorted by TS. A zero from means the
// beginning of time; a zero to means no upper bound. Records sharing an ID
// are deduped: the last-appended occurrence wins.
func (s *Store) Scan(source, stream string, from, to time.Time) ([]core.Record, error) {
	if err := validateName("source", source); err != nil {
		return nil, err
	}
	if err := validateName("stream", stream); err != nil {
		return nil, err
	}

	files, err := s.dayFiles(source, stream, from, to)
	if err != nil {
		return nil, err
	}

	var out []core.Record
	byID := make(map[string]int) // ID -> index in out, for last-wins dedup
	for _, path := range files {
		if err := scanFile(path, func(r core.Record) {
			if !from.IsZero() && r.TS.Before(from) {
				return
			}
			if !to.IsZero() && !r.TS.Before(to) {
				return
			}
			if r.ID != "" {
				if i, ok := byID[r.ID]; ok {
					out[i] = r
					return
				}
				byID[r.ID] = len(out)
			}
			out = append(out, r)
		}); err != nil {
			return nil, err
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].TS.Before(out[j].TS) })
	return out, nil
}

// dayFiles lists the stream's day files overlapping [from, to), in date order.
func (s *Store) dayFiles(source, stream string, from, to time.Time) ([]string, error) {
	dir := filepath.Join(s.root, source, stream)
	var fromDay, toDay string
	if !from.IsZero() {
		fromDay = from.UTC().Format(dayFormat)
	}
	if !to.IsZero() {
		toDay = to.UTC().Format(dayFormat)
	}

	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) && path == dir {
				return filepath.SkipAll // stream has no data yet
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		m := fileRe.FindStringSubmatch(d.Name())
		if m == nil {
			return nil
		}
		day := m[1]
		if fromDay != "" && day < fromDay {
			return nil
		}
		if toDay != "" && day > toDay {
			return nil
		}
		files = append(files, path)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("listing %s/%s: %w", source, stream, err)
	}
	sort.Slice(files, func(i, j int) bool {
		return filepath.Base(files[i]) < filepath.Base(files[j])
	})
	return files, nil
}

func scanFile(path string, emit func(core.Record)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var r core.Record
		if err := json.Unmarshal(line, &r); err != nil {
			return fmt.Errorf("%s:%d: %w", path, lineNo, err)
		}
		emit(r)
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	return nil
}

// String returns the store root, for logging.
func (s *Store) String() string { return strings.TrimSuffix(s.root, "/") }
