package rules

import (
	"strings"
	"testing"

	"github.com/siddarthkay/slopcop/internal/source"
)

const bridgeNote = "JS numbers are doubles; anything that is not a usable timestamp means leave the copy dated now"

func added(path, text string) *source.File {
	var entries []source.Entry
	for i, line := range strings.Split(text, "\n") {
		entries = append(entries, source.Entry{Num: i + 1, Text: []byte(line)})
	}
	return source.ParseEntries(path, entries)
}

func TestRepeatedComments(t *testing.T) {
	wrapped := "// " + strings.Replace(bridgeNote, " usable", "\n// usable", 1) + "\nval t = 0L"
	cases := map[string]struct {
		files []*source.File
		want  int
	}{
		"wrapped differently in two languages": {[]*source.File{
			added("a.mm", "// "+bridgeNote+"\nint t = 0;"), added("b.kt", wrapped)}, 1},
		"twice in one file": {[]*source.File{
			added("a.go", "// "+bridgeNote+"\nx := 0\n\n// "+bridgeNote+"\ny := 0")}, 1},
		"once": {[]*source.File{added("a.go", "// "+bridgeNote+"\nx := 0")}, 0},
		"a short phrase in common": {[]*source.File{
			added("a.go", "// the copy is dated now\nx := 0"), added("b.go", "// the copy is dated now\ny := 0")}, 0},
		"a licence header": {[]*source.File{
			added("a.go", "// Copyright "+bridgeNote+"\nx := 0"), added("b.go", "// Copyright "+bridgeNote+"\ny := 0")}, 0},
		"a test": {[]*source.File{
			added("a.go", "// "+bridgeNote+"\nx := 0"), added("a_test.go", "// "+bridgeNote+"\ny := 0")}, 0},
	}
	for name, c := range cases {
		if got := repeatedComments(c.files); len(got) != c.want {
			t.Errorf("%s: got %d hits, want %d", name, len(got), c.want)
		}
	}
}

func TestRepeatedCommentNamesTheOriginal(t *testing.T) {
	hits := repeatedComments([]*source.File{
		added("a.go", "x := 0\n// "+bridgeNote), added("b.go", "// "+bridgeNote)})
	if len(hits) != 1 || hits[0].File.Path != "b.go" || !strings.Contains(hits[0].Message, "a.go:2") {
		t.Fatalf("got %+v", hits)
	}
}

func TestCommentHeavyChange(t *testing.T) {
	lines := func(comments, code int) string {
		return strings.TrimSuffix(strings.Repeat("// why\n", comments)+strings.Repeat("x := 1\n", code), "\n")
	}
	cases := map[string]struct {
		files []*source.File
		want  string
	}{
		"a third, spread thin": {[]*source.File{added("a.go", lines(12, 40)), added("b.go", lines(20, 24))}, "b.go"},
		"well under":           {[]*source.File{added("a.go", lines(30, 200))}, ""},
		"too small to judge":   {[]*source.File{added("a.go", lines(20, 10))}, ""},
		"all in tests":         {[]*source.File{added("a_test.go", lines(40, 40))}, ""},
	}
	for name, c := range cases {
		got := ""
		if hits := commentHeavyChange(c.files); len(hits) > 0 {
			got = hits[0].File.Path
		}
		if got != c.want {
			t.Errorf("%s: pointed at %q, want %q", name, got, c.want)
		}
	}
}
