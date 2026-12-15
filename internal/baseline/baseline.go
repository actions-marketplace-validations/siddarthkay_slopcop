// Package baseline records the slop that predates SlopCop, so a repository
// with twenty years of history can adopt the check without going red on day
// one for code nobody has touched this decade.
//
// A baseline is a set of fingerprints, not line numbers. Inserting a hundred
// lines above a known finding does not resurrect it, and reformatting a file
// does not either, but changing what a line actually says does — which is the
// point. Old slop stays visible in the debt report and in the standing issue;
// it just does not fail anybody's build.
package baseline

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/siddarthkay/slopcop/internal/finding"
)

// Version is bumped when the fingerprint scheme changes, which invalidates
// every stored entry. A baseline from an older scheme is ignored rather than
// misapplied.
const Version = 1

// Baseline is the on-disk file.
type Baseline struct {
	Version   int      `json:"version"`
	CreatedAt string   `json:"createdAt"`
	Commit    string   `json:"commit,omitempty"`
	Counts    Counts   `json:"counts"`
	Entries   []Entry  `json:"entries"`
	Notes     []string `json:"notes,omitempty"`
}

// Counts is what the baseline froze, for the debt report.
type Counts struct {
	Error int `json:"error"`
	Warn  int `json:"warn"`
	Info  int `json:"info"`
}

// Entry is one accepted finding.
type Entry struct {
	Fingerprint string `json:"fp"`
	Rule        string `json:"rule"`
	Path        string `json:"path"`
	// Line is informational only. Nothing matches on it.
	Line int `json:"line,omitempty"`
}

// Set is a loaded baseline, ready to filter.
type Set struct {
	file  *Baseline
	index map[string]struct{}
	// used records which entries matched, so a stale baseline can be pruned.
	used map[string]struct{}
}

// Empty is a baseline that accepts nothing.
func Empty() *Set { return &Set{index: map[string]struct{}{}, used: map[string]struct{}{}} }

// Load reads a baseline. A missing file is not an error: most repositories will
// not have one, and the answer is the same as an empty baseline.
func Load(path string) (*Set, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Empty(), nil
	}
	if err != nil {
		return nil, err
	}

	var b Baseline
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if b.Version != Version {
		return Empty(), fmt.Errorf("%s: baseline version %d, want %d; regenerate it with `slopcop baseline`",
			path, b.Version, Version)
	}

	s := &Set{file: &b, index: make(map[string]struct{}, len(b.Entries)), used: map[string]struct{}{}}
	for _, e := range b.Entries {
		s.index[e.Fingerprint] = struct{}{}
	}
	return s, nil
}

// Len is the number of accepted findings.
func (s *Set) Len() int {
	if s == nil {
		return 0
	}
	return len(s.index)
}

// Has reports whether a finding is already accepted.
func (s *Set) Has(f finding.Finding) bool {
	if s == nil || len(s.index) == 0 {
		return false
	}
	fp := f.Fingerprint()
	_, ok := s.index[fp]
	if ok {
		s.used[fp] = struct{}{}
	}
	return ok
}

// Filter splits findings into the ones that are new and the ones the baseline
// already accepted.
func (s *Set) Filter(all []finding.Finding) (fresh, known []finding.Finding) {
	if s == nil || len(s.index) == 0 {
		return all, nil
	}
	for _, f := range all {
		if s.Has(f) {
			known = append(known, f)
			continue
		}
		fresh = append(fresh, f)
	}
	return fresh, known
}

// Stale returns entries that matched nothing in the last scan, which means the
// slop was fixed and the baseline can shrink.
func (s *Set) Stale() []Entry {
	if s == nil || s.file == nil {
		return nil
	}
	var out []Entry
	for _, e := range s.file.Entries {
		if _, ok := s.used[e.Fingerprint]; !ok {
			out = append(out, e)
		}
	}
	return out
}

// Debt is the frozen counts, for reporting how much is owed.
func (s *Set) Debt() Counts {
	if s == nil || s.file == nil {
		return Counts{}
	}
	return s.file.Counts
}

// Write records findings as the new baseline. Entries are sorted so the file
// is stable across runs and a diff of it is readable.
func Write(path, commit string, findings []finding.Finding) (*Baseline, error) {
	counts := finding.Tally(findings)
	b := &Baseline{
		Version:   Version,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Commit:    commit,
		Counts:    Counts{Error: counts.Error, Warn: counts.Warn, Info: counts.Info},
		Entries:   make([]Entry, 0, len(findings)),
		Notes: []string{
			"Slop that predates SlopCop. New findings are not in here and will fail the check.",
			"Regenerate after a cleanup with `slopcop baseline`. Prune fixed entries with `slopcop baseline --prune`.",
		},
	}

	seen := make(map[string]struct{}, len(findings))
	for _, f := range findings {
		fp := f.Fingerprint()
		if _, dup := seen[fp]; dup {
			continue
		}
		seen[fp] = struct{}{}
		b.Entries = append(b.Entries, Entry{Fingerprint: fp, Rule: f.RuleID, Path: f.Path, Line: f.Line})
	}
	sort.Slice(b.Entries, func(i, j int) bool {
		if b.Entries[i].Path != b.Entries[j].Path {
			return b.Entries[i].Path < b.Entries[j].Path
		}
		if b.Entries[i].Line != b.Entries[j].Line {
			return b.Entries[i].Line < b.Entries[j].Line
		}
		return b.Entries[i].Fingerprint < b.Entries[j].Fingerprint
	})

	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return nil, err
	}
	data = append(data, '\n')

	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	return b, os.WriteFile(path, data, 0o644)
}
