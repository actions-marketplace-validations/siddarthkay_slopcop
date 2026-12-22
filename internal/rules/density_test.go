package rules

import (
	"strings"
	"testing"

	"github.com/siddarthkay/slopcop/internal/source"
)

// Which comment lines count against a file. The density rules used to count
// all of them alike.
func TestCommentaryCountsOnlyTheCommentsNobodyKeeps(t *testing.T) {
	long := "// " + strings.Repeat("the segment is flushed before the index is written ", 4)
	cases := map[string]struct {
		src  string
		want int
	}{
		"a short remark inside a function": {
			"func run() {\n\t// reset\n\tn = 0\n}", 1},
		"a licence header": {
			"// Copyright 2026 The Authors.\n// SPDX-License-Identifier: MIT\n\npackage store", 0},
		"thirty words of explanation": {
			long + "\nfunc flush() {}", 0},
		"the documentation of an exported name": {
			"// Open returns a store backed by the directory, creating it when absent.\nfunc Open(dir string) (*Store, error) {", 0},
		"documentation that only repeats the name": {
			"// GetUserName gets the user name.\nfunc GetUserName() string {", 1},
		"the documentation of an exported field": {
			"type Options struct {\n\t// Root is where the scan starts.\n\tRoot string\n}", 0},
		"a remark on a private function": {
			"// helper for the loop below\nfunc step() {", 1},
		"a remark that repeats the line under it": {
			"func run() {\n\t// increment the retry count\n\tretryCount++\n}", 1},
	}
	for name, c := range cases {
		f := source.Parse("store.go", []byte(c.src))
		if got, _ := commentary(f); got != c.want {
			t.Errorf("%s: counted %d comment lines, want %d", name, got, c.want)
		}
	}
}

// A file that is mostly documentation and a header is not bloated, whatever
// share of its lines are comments.
func TestCommentBloatLeavesDocumentationAlone(t *testing.T) {
	var documented, narrated strings.Builder
	documented.WriteString("// Copyright 2026 The Authors.\n// SPDX-License-Identifier: MIT\n\npackage store\n\n")
	narrated.WriteString("package store\n\nfunc run() {\n")
	for i := 0; i < 20; i++ {
		documented.WriteString("// Field holds one setting read from the config file at start.\n// It is not written after that.\nField" + strings.Repeat("x", i) + " int\n\n")
		narrated.WriteString("\t// set the value\n\t// to zero now\n\tn = 0\n")
	}
	narrated.WriteString("}\n")

	bloat := func(src string) int {
		for _, rule := range densityRules {
			if rule.ID == "density/comment-bloat" {
				return rule.Fn(source.Parse("store.go", []byte(src)))
			}
		}
		t.Fatal("density/comment-bloat is gone")
		return 0
	}
	if at := bloat(documented.String()); at != 0 {
		t.Errorf("documentation and a header were reported as bloat at line %d", at)
	}
	if at := bloat(narrated.String()); at == 0 {
		t.Error("two lines of narration for every line of code were not reported")
	}
}

// A description is held to a length that grows with the change it describes.
// The same six hundred words are too many for a one-line fix and in proportion
// for a thousand added lines.
func TestDescriptionCapsGrowWithTheChange(t *testing.T) {
	body := strings.Repeat("word ", 600) + "\n" + strings.Repeat("- one more point\n", 12)
	fires := func(id string, additions int) bool {
		for _, rule := range prRules {
			if rule.ID == id {
				return rule.Fn(&PR{Body: body, Additions: additions})
			}
		}
		t.Fatalf("%s is gone", id)
		return false
	}
	for _, id := range []string{"pr/wall-of-text", "pr/uncapped-list"} {
		if !fires(id, 1) {
			t.Errorf("%s: not reported on a one-line change", id)
		}
		if fires(id, 1000) {
			t.Errorf("%s: reported on a thousand-line change", id)
		}
	}
}
