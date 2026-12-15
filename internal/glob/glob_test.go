package glob

import "testing"

func TestMatch(t *testing.T) {
	cases := []struct {
		pattern string
		path    string
		want    bool
	}{
		{"**/node_modules/**", "a/b/node_modules/x/y.js", true},
		{"**/node_modules/**", "node_modules/x.js", true},
		{"**/node_modules/**", "src/nodemodules/x.js", false},
		{"*.go", "main.go", true},
		{"*.go", "pkg/main.go", false},
		{"**/*.go", "pkg/main.go", true},
		{"**/*.go", "main.go", true},
		{"src/**", "src/a/b/c.ts", true},
		{"src/**", "test/a.ts", false},
		{"vendor", "vendor/x/y.go", true},
		{"vendor", "third_party/vendor.go", false},
		{"docs/", "docs/guide.md", true},
		{"**/*.{js,ts}", "a/b.ts", true},
		{"**/*.{js,ts}", "a/b.py", false},
		{"a?c.go", "abc.go", true},
		{"a?c.go", "abbc.go", false},
		{"prose/*", "prose/emoji", true},
		{"prose/*", "code/emoji", false},
	}
	for _, tc := range cases {
		set := Compile([]string{tc.pattern})
		if got := set.Match(tc.path); got != tc.want {
			t.Errorf("%q against %q: got %v, want %v", tc.pattern, tc.path, got, tc.want)
		}
	}
}

func TestWhichReportsThePatternThatMatched(t *testing.T) {
	set := Compile([]string{"**/*.md", "**/vendor/**"})
	if got := set.Which("a/vendor/b.go"); got != "**/vendor/**" {
		t.Errorf("got %q, want the vendor pattern", got)
	}
	if got := set.Which("main.go"); got != "" {
		t.Errorf("got %q for a path nothing matches", got)
	}
}

func TestNilSetMatchesNothing(t *testing.T) {
	var set *Set
	if set.Match("anything") || set.Len() != 0 {
		t.Error("a nil set claimed a match")
	}
}

func TestDotsAreLiteral(t *testing.T) {
	set := Compile([]string{"*.go"})
	if set.Match("maingo") {
		t.Error("the dot was treated as a wildcard")
	}
}
