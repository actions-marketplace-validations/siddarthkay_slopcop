package runner

import (
	"reflect"
	"testing"

	"github.com/siddarthkay/slopcop/internal/diff"
	"github.com/siddarthkay/slopcop/internal/finding"
)

// A linter reads the whole file, and most of what it says about lines the
// change did not add is not the author's to answer for. A blanket suppression
// further up the file is: it decides what is reported about the new lines.
func TestRestrictToAddedKeepsFileScopedFindingsOffTheAddedLines(t *testing.T) {
	files := []diff.File{{Path: "a.py", Patch: []byte("@@ -10,2 +10,3 @@\n context\n+added = 1\n context\n")}}
	found := []finding.Finding{
		{RuleID: "code/debug-logging", Path: "a.py", Line: 11},
		{RuleID: "code/debug-logging", Path: "a.py", Line: 3},
		{RuleID: "artifact/blanket-suppression", Path: "a.py", Line: 1},
		{RuleID: "structure/dead-parameter", Path: "a.py", Line: 40},
		{RuleID: "artifact/blanket-suppression", Path: "untouched.py", Line: 1},
	}

	// The one on an added line, and the two file-scoped ones in the file the
	// change edited.
	want := []finding.Finding{found[0], found[2], found[3]}
	if got := restrictToAdded(found, files); !reflect.DeepEqual(got, want) {
		t.Errorf("kept %+v, want %+v", got, want)
	}
}
