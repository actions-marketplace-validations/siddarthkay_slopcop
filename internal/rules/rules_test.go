package rules

import "testing"

// TestFixtures runs every rule against its own examples. A rule and its
// examples living in the same struct literal is the point: neither can drift
// without the other failing.
func TestFixtures(t *testing.T) {
	for _, err := range All().Verify() {
		t.Error(err)
	}
}

func TestPrefilterCoverage(t *testing.T) {
	r := All()
	always := len(r.Always())
	if total := len(r.Line); always*4 > total {
		t.Errorf("%d of %d line rules have no literal prefilter; that is the scan's hot loop",
			always, total)
	}
	t.Logf("%d line rules, %d always-run, automaton has %d nodes",
		len(r.Line), always, r.Matcher().Nodes())
}
