package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/siddarthkay/slopcop/internal/config"
	"github.com/siddarthkay/slopcop/internal/finding"
	"github.com/siddarthkay/slopcop/internal/rules"
	"github.com/siddarthkay/slopcop/internal/source"
)

func lint(t *testing.T, path, content string) []finding.Finding {
	t.Helper()
	return New("", config.Default()).LintSource(path, []byte(content))
}

func ruleIDs(found []finding.Finding) []string {
	out := make([]string, 0, len(found))
	for _, f := range found {
		out = append(out, f.RuleID)
	}
	return out
}

func contains(list []string, want string) bool {
	for _, got := range list {
		if got == want {
			return true
		}
	}
	return false
}

func TestFindingsCarryTheRightLine(t *testing.T) {
	src := "package main\n\nfunc main() {\n\t// TODO: implement the retry path\n}\n"
	found := lint(t, "main.go", src)

	var todo *finding.Finding
	for i := range found {
		if found[i].RuleID == "artifact/todo-stub" {
			todo = &found[i]
		}
	}
	if todo == nil {
		t.Fatalf("the stub was not reported: %v", ruleIDs(found))
	}
	if todo.Line != 4 {
		t.Errorf("reported line %d, want 4", todo.Line)
	}
	if !strings.Contains(todo.Snippet, "TODO") {
		t.Errorf("snippet is %q, want the offending line", todo.Snippet)
	}
}

// Prose rules judge human language. An identifier that happens to contain a
// flagged word is not prose, and reporting it would be the noise that gets a
// check switched off.
func TestProseRulesDoNotFireOnCode(t *testing.T) {
	found := lint(t, "main.go", "package main\n\nvar seamlessMigration = leveragePool()\n")
	if got := ruleIDs(found); contains(got, "prose/importance-inflation") || contains(got, "prose/fake-strong-verbs") {
		t.Errorf("a prose rule fired on an identifier: %v", got)
	}
}

func TestCommentRulesDoNotFireOnMarkdownBody(t *testing.T) {
	found := lint(t, "README.md", "Imports\n\nStep 1: run the thing\n")
	if got := ruleIDs(found); contains(got, "comment/section-label") || contains(got, "comment/narration") {
		t.Errorf("a comment rule fired on documentation: %v", got)
	}
}

func TestFencedCodeInMarkdownIsNotJudgedAsProse(t *testing.T) {
	src := "# Title\n\n```go\n// It's not a cache, it's an index.\nvar x = 1\n```\n"
	if got := ruleIDs(lint(t, "a.md", src)); contains(got, "prose/binary-contrast") {
		t.Errorf("a rule fired inside a fenced sample: %v", got)
	}
}

// A rule that reads structure has to refuse when it has only been shown part of
// the file, or every answer is a guess about the lines it cannot see.
func TestWholeFileRulesSkipDiffHunks(t *testing.T) {
	long := strings.Repeat("export { a } from './a';\n", 5)
	if got := ruleIDs(lint(t, "index.ts", long)); !contains(got, "shape/barrel-file") {
		t.Fatalf("a whole file of re-exports was not reported: %v", got)
	}

	entries := []source.Entry{
		{Num: 40, Text: []byte("export { a } from './a';")},
		{Num: 41, Text: []byte("export { b } from './b';")},
		{Num: 42, Text: []byte("export { c } from './c';")},
	}
	found := New("", config.Default()).LintEntries("index.ts", entries)
	if contains(ruleIDs(found), "shape/barrel-file") {
		t.Error("a hunk of three re-exports was judged as if it were the whole file")
	}
}

// Neighbours only count when they were actually adjacent. In a hunk the next
// entry can be fifty lines further down.
func TestNeighbourRulesRespectGapsInAHunk(t *testing.T) {
	adjacent := []source.Entry{
		{Num: 10, Text: []byte("} catch (e) {")},
		{Num: 11, Text: []byte("}")},
	}
	if got := ruleIDs(New("", config.Default()).LintEntries("a.js", adjacent)); !contains(got, "code/empty-catch") {
		t.Fatalf("an empty catch on adjacent lines was missed: %v", got)
	}

	apart := []source.Entry{
		{Num: 10, Text: []byte("} catch (e) {")},
		{Num: 80, Text: []byte("}")},
	}
	if got := ruleIDs(New("", config.Default()).LintEntries("a.js", apart)); contains(got, "code/empty-catch") {
		t.Error("two lines seventy apart were treated as neighbours")
	}
}

func TestDisabledRuleProducesNothing(t *testing.T) {
	cfg := config.MustResolve(config.File{Disable: []string{"artifact/todo-stub"}})
	found := New("", cfg).LintSource("main.go", []byte("// TODO: implement it\n"))
	if contains(ruleIDs(found), "artifact/todo-stub") {
		t.Error("a disabled rule still reported")
	}
}

func TestSeverityOverrideReachesTheFinding(t *testing.T) {
	cfg := config.MustResolve(config.File{Severity: map[string]string{"comment/banner": "error"}})
	found := New("", cfg).LintSource("main.go", []byte("// ==========================\n"))
	if len(found) == 0 {
		t.Fatal("the banner was not reported at all")
	}
	for _, f := range found {
		if f.RuleID == "comment/banner" && f.Severity != finding.Error {
			t.Errorf("severity is %s, want the configured error", f.Severity)
		}
	}
}

func TestScanPathsReadsATreeInParallel(t *testing.T) {
	root := t.TempDir()
	var paths []string
	for i := 0; i < 40; i++ {
		name := filepath.Join("pkg", "file"+string(rune('a'+i%26))+string(rune('0'+i/26))+".go")
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		body := "package pkg\n\n// TODO: implement this\nfunc f() {}\n"
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, name)
	}

	eng := New(root, config.Default())
	eng.Workers = 8
	res, err := eng.ScanPaths(context.Background(), paths)
	if err != nil {
		t.Fatal(err)
	}
	if res.Stats.Files != 40 {
		t.Errorf("scanned %d files, want 40", res.Stats.Files)
	}
	if len(res.Findings) < 40 {
		t.Errorf("got %d findings from 40 files that each have one", len(res.Findings))
	}

	// Sorting has to be deterministic or a baseline diff is noise.
	for i := 1; i < len(res.Findings); i++ {
		a, b := res.Findings[i-1], res.Findings[i]
		if a.Severity < b.Severity {
			t.Fatalf("findings are not ordered worst-first at %d", i)
		}
	}
}

func TestBinaryFilesAreSkipped(t *testing.T) {
	if !IsBinary([]byte{'a', 0, 'b'}) {
		t.Error("a NUL byte did not mark the content as binary")
	}
	if IsBinary([]byte("package main\n")) {
		t.Error("ordinary source was called binary")
	}
}

func TestPullRequestRules(t *testing.T) {
	eng := New("", config.Default())
	found := eng.LintPullRequest(&pullRequestFixture)
	got := ruleIDs(found)

	for _, want := range []string{"pr/preamble", "pr/closer", "pr/ai-attribution"} {
		if !contains(got, want) {
			t.Errorf("%s did not fire on a description that has it: %v", want, got)
		}
	}
}

var pullRequestFixture = rules.PR{
	Title: "Add retry support to the uploader",
	Body: `In this PR, I add retry support.

Let me know if you have any questions!

🤖 Generated with Claude Code`,
	Additions: 40,
	MaxAdded:  1000,
}

// One corrective contrast is ordinary engineering prose. It is reported for
// information and nothing fails on it.
func TestOneProseTellIsInformation(t *testing.T) {
	found := lint(t, "notes.md", "The index is rebuilt on boot. It's not a cache, it's the only copy.\n")
	for _, f := range found {
		if f.RuleID == "density/prose-tells" {
			t.Errorf("one contrast was reported as a pattern: %+v", f)
		}
		if f.RuleID == "prose/binary-contrast" && f.Severity != finding.Info {
			t.Errorf("one contrast is %s, want info", f.Severity)
		}
	}
	if !contains(ruleIDs(found), "prose/binary-contrast") {
		t.Error("the contrast was not reported at all")
	}
}

// The same construction three times in a short text is a habit of the text.
func TestRepeatedProseTellsAreReportedAsARate(t *testing.T) {
	src := "It's not a cache, it's an index.\n" +
		"It's not a queue, it's a log.\n" +
		"It's not a lock, it's a lease.\n"
	var tells []finding.Finding
	for _, f := range lint(t, "notes.md", src) {
		if f.RuleID == "density/prose-tells" {
			tells = append(tells, f)
		}
	}
	if len(tells) != 1 || tells[0].Line != 1 || tells[0].Severity != finding.Warn {
		t.Fatalf("got %+v, want one warning on the first line", tells)
	}
}

// A long document earns a few of these words honestly. The rate is what is
// judged, so the same three uses that condemn a paragraph pass in a manual.
func TestProseTellsAreJudgedAgainstLength(t *testing.T) {
	filler := strings.Repeat("The writer flushes the buffer when the segment is closed by the caller.\n", 80)
	src := "The store is robust against a torn write.\n" + filler +
		"A robust checksum covers every record.\n" + filler +
		"Recovery is robust to a missing tail.\n"
	if got := ruleIDs(lint(t, "manual.md", src)); contains(got, "density/prose-tells") {
		t.Errorf("three uses in two thousand words were reported as a pattern: %v", got)
	}
}
