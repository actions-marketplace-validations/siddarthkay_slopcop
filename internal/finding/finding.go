// Package finding is the one shape every part of SlopCop speaks in. Native
// rules, the Go AST analyser and every external linter adapter all reduce to a
// Finding, so reporting, baselines and caching never learn where a result came
// from.
package finding

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strings"
)

// Severity decides whether a finding fails the build.
type Severity uint8

const (
	Off Severity = iota
	Info
	Warn
	Error
)

var severityNames = [...]string{"off", "info", "warn", "error"}

func (s Severity) String() string {
	if int(s) < len(severityNames) {
		return severityNames[s]
	}
	return "unknown"
}

// ParseSeverity reads a severity from config. An unknown word is an error the
// caller should surface rather than silently downgrade.
func ParseSeverity(s string) (Severity, error) {
	for i, name := range severityNames {
		if strings.EqualFold(s, name) {
			return Severity(i), nil
		}
	}
	switch strings.ToLower(s) {
	case "warning":
		return Warn, nil
	case "err", "fail":
		return Error, nil
	case "none", "ignore", "disabled":
		return Off, nil
	}
	return Off, fmt.Errorf("unknown severity %q: want off, info, warn or error", s)
}

// MarshalJSON writes the name, not the number, so a JSON report stays readable
// and a baseline file stays diffable.
func (s Severity) MarshalJSON() ([]byte, error) { return []byte(`"` + s.String() + `"`), nil }

func (s *Severity) UnmarshalJSON(b []byte) error {
	parsed, err := ParseSeverity(strings.Trim(string(b), `"`))
	if err != nil {
		return err
	}
	*s = parsed
	return nil
}

// Finding is one thing wrong, at one place.
type Finding struct {
	RuleID   string   `json:"rule"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
	Path     string   `json:"path"`
	Line     int      `json:"line"`
	EndLine  int      `json:"endLine,omitempty"`
	Col      int      `json:"col,omitempty"`
	Snippet  string   `json:"snippet,omitempty"`
	// Source names who found it: "slopcop" for a native rule, otherwise the
	// adapter, so a noisy external linter can be switched off by name.
	Source string `json:"source"`
	// Fix is a one-line suggestion when the finder offered one.
	Fix string `json:"fix,omitempty"`
}

// Fingerprint identifies a finding across edits that move it. It deliberately
// excludes the line number and includes the snippet, so inserting a hundred
// lines above a finding does not resurrect it in the baseline.
func (f Finding) Fingerprint() string {
	h := fnv64(f.Path)
	h = fnv64From(h, "\x00"+f.RuleID)
	h = fnv64From(h, "\x00"+normaliseSnippet(f.Snippet))

	var b [8]byte
	binary.BigEndian.PutUint64(b[:], h)
	return fmt.Sprintf("%x", b)
}

// normaliseSnippet collapses whitespace so a reformat does not count as a new
// finding.
func normaliseSnippet(s string) string { return strings.Join(strings.Fields(s), " ") }

// PullRequest and CommitLabel stand in for a path when a finding is about the
// words around a change and not about a file in it.
const (
	PullRequest = "pull request"
	CommitLabel = "commit "
)

// InTree reports whether the finding points at a file. The rest have nowhere
// to be annotated.
func (f Finding) InTree() bool {
	return f.Path != PullRequest && !strings.HasPrefix(f.Path, CommitLabel)
}

// Location renders path:line, or just the path for findings with no line.
func (f Finding) Location() string {
	if f.Line > 0 {
		return fmt.Sprintf("%s:%d", f.Path, f.Line)
	}
	return f.Path
}

// Counts is a tally by severity.
type Counts struct {
	Error int `json:"error"`
	Warn  int `json:"warn"`
	Info  int `json:"info"`
}

// Total is every finding regardless of severity.
func (c Counts) Total() int { return c.Error + c.Warn + c.Info }

// Tally counts a slice of findings.
func Tally(fs []Finding) Counts {
	var c Counts
	for _, f := range fs {
		switch f.Severity {
		case Error:
			c.Error++
		case Warn:
			c.Warn++
		case Info:
			c.Info++
		}
	}
	return c
}

// Sort orders findings the way a person reads them: worst first, then by file,
// then down the file.
func Sort(fs []Finding) {
	sort.SliceStable(fs, func(i, j int) bool {
		a, b := fs[i], fs[j]
		if a.Severity != b.Severity {
			return a.Severity > b.Severity
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.RuleID < b.RuleID
	})
}

// Files is the number of distinct files with a finding.
func Files(fs []Finding) int {
	seen := make(map[string]struct{}, len(fs))
	for _, f := range fs {
		seen[f.Path] = struct{}{}
	}
	return len(seen)
}

// TallyBy groups findings by an arbitrary key, most frequent first.
func TallyBy(fs []Finding, key func(Finding) string) []Pair {
	counts := map[string]int{}
	for _, f := range fs {
		counts[key(f)]++
	}
	pairs := make([]Pair, 0, len(counts))
	for k, n := range counts {
		pairs = append(pairs, Pair{k, n})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].Count != pairs[j].Count {
			return pairs[i].Count > pairs[j].Count
		}
		return pairs[i].Name < pairs[j].Name
	})
	return pairs
}

// Pair is one row of a tally.
type Pair struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

const (
	fnvOffset = 14695981039346656037
	fnvPrime  = 1099511628211
)

func fnv64(s string) uint64 { return fnv64From(fnvOffset, s) }

func fnv64From(h uint64, s string) uint64 {
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= fnvPrime
	}
	return h
}
