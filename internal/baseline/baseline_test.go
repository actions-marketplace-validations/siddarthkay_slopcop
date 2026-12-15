package baseline

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/siddarthkay/slopcop/internal/finding"
)

func sample() []finding.Finding {
	return []finding.Finding{
		{RuleID: "prose/emoji", Path: "README.md", Line: 3, Snippet: "Ship it 🚀", Severity: finding.Warn},
		{RuleID: "artifact/todo-stub", Path: "main.go", Line: 12, Snippet: "// TODO: implement", Severity: finding.Error},
	}
}

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".slopcop-baseline.json")
	if _, err := Write(path, "abc123", sample()); err != nil {
		t.Fatal(err)
	}

	set, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if set.Len() != 2 {
		t.Fatalf("loaded %d entries, want 2", set.Len())
	}

	fresh, known := set.Filter(sample())
	if len(fresh) != 0 || len(known) != 2 {
		t.Errorf("got %d new and %d known, want 0 and 2", len(fresh), len(known))
	}
}

// The reason for fingerprinting on content rather than position: inserting
// lines above a known finding must not resurrect it, or a baseline is useless
// the moment anybody edits a file.
func TestMovedFindingStaysAccepted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.json")
	if _, err := Write(path, "", sample()); err != nil {
		t.Fatal(err)
	}
	set, _ := Load(path)

	moved := sample()
	moved[0].Line = 300
	moved[1].Line = 4001

	fresh, known := set.Filter(moved)
	if len(fresh) != 0 {
		t.Errorf("moving a finding made it new again: %v", fresh)
	}
	if len(known) != 2 {
		t.Errorf("recognised %d of 2 moved findings", len(known))
	}
}

func TestReformattingDoesNotCountAsNew(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.json")
	if _, err := Write(path, "", sample()); err != nil {
		t.Fatal(err)
	}
	set, _ := Load(path)

	reindented := sample()
	reindented[1].Snippet = "//    TODO:   implement"

	if fresh, _ := set.Filter(reindented); len(fresh) != 0 {
		t.Errorf("whitespace changed the fingerprint: %v", fresh)
	}
}

func TestChangedContentIsNew(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.json")
	if _, err := Write(path, "", sample()); err != nil {
		t.Fatal(err)
	}
	set, _ := Load(path)

	edited := sample()
	edited[1].Snippet = "// TODO: implement the other thing"

	fresh, _ := set.Filter(edited)
	if len(fresh) != 1 {
		t.Errorf("got %d new findings, want 1: editing the line is a new decision", len(fresh))
	}
}

func TestStaleEntriesAreReported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.json")
	if _, err := Write(path, "", sample()); err != nil {
		t.Fatal(err)
	}
	set, _ := Load(path)

	set.Filter(sample()[:1]) // only the first one is still there
	stale := set.Stale()
	if len(stale) != 1 || stale[0].Rule != "artifact/todo-stub" {
		t.Errorf("got %v, want the one entry that matched nothing", stale)
	}
}

func TestMissingFileIsNotAnError(t *testing.T) {
	set, err := Load(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatalf("a missing baseline should be the same as an empty one: %v", err)
	}
	if set.Len() != 0 {
		t.Errorf("an absent file produced %d entries", set.Len())
	}
}

func TestWrongVersionIsRejectedLoudly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.json")
	if err := os.WriteFile(path, []byte(`{"version":0,"entries":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := Load(path)
	if err == nil {
		t.Error("a baseline from an older scheme was accepted silently")
	}
	if set.Len() != 0 {
		t.Error("a rejected baseline still accepted findings")
	}
}

func TestFileIsStableAcrossWrites(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.json")
	b := filepath.Join(dir, "b.json")

	shuffled := []finding.Finding{sample()[1], sample()[0]}
	if _, err := Write(a, "sha", sample()); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(b, "sha", shuffled); err != nil {
		t.Fatal(err)
	}

	first, _ := os.ReadFile(a)
	second, _ := os.ReadFile(b)
	if string(stripTimestamp(first)) != string(stripTimestamp(second)) {
		t.Error("the same findings in a different order produced a different file")
	}
}

// stripTimestamp removes the createdAt line, which is the one field that is
// meant to differ between two writes.
func stripTimestamp(data []byte) []byte {
	var out []byte
	for _, line := range splitLines(data) {
		if len(line) > 0 && containsSub(line, `"createdAt"`) {
			continue
		}
		out = append(out, line...)
		out = append(out, '\n')
	}
	return out
}

func splitLines(data []byte) [][]byte {
	var out [][]byte
	start := 0
	for i, c := range data {
		if c == '\n' {
			out = append(out, data[start:i])
			start = i + 1
		}
	}
	return append(out, data[start:])
}

func containsSub(haystack []byte, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if string(haystack[i:i+len(needle)]) == needle {
			return true
		}
	}
	return false
}
