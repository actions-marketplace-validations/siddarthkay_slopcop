package adapters

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/siddarthkay/slopcop/internal/config"
)

// standIn writes a shell script to run in a linter's place and returns a
// repository root for it to run in.
func standIn(t *testing.T, name, script string, files ...string) (bin, root string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in linter is a shell script")
	}
	root = t.TempDir()
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(root, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin = filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, root
}

func execute(a Adapter, bin, root string, paths ...string) ([]string, error) {
	found, err := a.Execute(context.Background(), Run{Root: root, Bin: bin, Paths: paths, Cfg: config.Default()})
	return reported(found), err
}

// Each linter here printed a report that parses and then exited with the
// status it keeps for a run that did not finish. The report is not an answer.
func TestAReportFromAFailedRunIsNotAnAnswer(t *testing.T) {
	cases := []struct {
		adapter Adapter
		script  string
		files   []string
		path    string
		says    string
	}{
		{&Ruff{}, `echo '[]'; echo 'ruff failed' >&2; exit 2`, nil, "a.py", "ruff failed"},
		{&Semgrep{}, `echo '{"results":[],"errors":[{"message":"Fatal error"}]}'; exit 2`, nil, "A.java", "Fatal error"},
		{&ESLint{}, `echo '[]'; echo 'Oops! Something went wrong!' >&2; exit 2`, []string{"eslint.config.js"}, "a.js", "Oops"},
		{&GolangCI{}, `echo '{"Issues":[]}'; echo 'context loading failed' >&2; exit 3`, []string{"go.mod"}, "a.go", "context loading failed"},
		{&Clippy{}, `echo '{"reason":"compiler-message","message":{"level":"error","message":"cannot find value x","spans":[{"file_name":"src/lib.rs","line_start":3,"is_primary":true}]}}'; exit 101`,
			nil, "src/lib.rs", "does not compile here, so nothing was linted: src/lib.rs:3: cannot find value x"},
	}
	for _, c := range cases {
		t.Run(c.adapter.Name(), func(t *testing.T) {
			bin, root := standIn(t, c.adapter.Bin(), c.script, c.files...)
			got, err := execute(c.adapter, bin, root, c.path)
			if err == nil || len(got) != 0 {
				t.Fatalf("got %v, %v", got, err)
			}
			if !strings.Contains(err.Error(), c.says) {
				t.Errorf("the error does not say what went wrong: %v", err)
			}
		})
	}
}

// eslint exits 1 when a rule set to "error" fires. That is the linter working.
func TestESLintFindingsAreNotAFailure(t *testing.T) {
	bin, root := standIn(t, "eslint",
		`echo '[{"filePath":"a.js","messages":[{"ruleId":"no-debugger","severity":2,"message":"x","line":4,"column":1}]}]'; exit 1`,
		"eslint.config.js")
	got, err := execute(&ESLint{}, bin, root, "a.js")
	if err != nil || !reflect.DeepEqual(got, []string{"a.js:4 code/debug-logging"}) {
		t.Fatalf("got %v, %v", got, err)
	}
}

// Semgrep exits zero after dropping a rule it could not load, with the results
// of the rules that did load beside the error. Those results answer for fewer
// questions than were asked.
func TestSemgrepRuleThatDidNotLoadFailsTheRun(t *testing.T) {
	bin, root := standIn(t, "semgrep", `cat <<'EOF'
{"results":[{"check_id":"tmp.slopcop-sleep-to-fix-race-java","path":"A.java","start":{"line":5,"col":5},"extra":{"message":"m","lines":"Thread.sleep(100);"}}],
 "errors":[{"level":"error","type":"Rule parse error","rule_id":"tmp.slopcop-empty-catch-java","message":"Rule parse error in rule tmp.slopcop-empty-catch-java:\n Invalid pattern for Java"}]}
EOF`)
	got, err := execute(&Semgrep{}, bin, root, "A.java")
	if err == nil || len(got) != 0 || !strings.Contains(err.Error(), "Invalid pattern for Java") {
		t.Fatalf("got %v, %v", got, err)
	}
}

// One file a linter could not parse costs that file and nothing else.
func TestAFileTheLinterCouldNotReadCostsOnlyThatFile(t *testing.T) {
	cases := []struct {
		adapter Adapter
		script  string
		files   []string
		good    string
		bad     string
		want    string
	}{
		{&Semgrep{}, `cat <<'EOF'
{"results":[{"check_id":"tmp.slopcop-sleep-to-fix-race-java","path":"A.java","start":{"line":5,"col":5},"extra":{"message":"m","lines":"Thread.sleep(100);"}}],
 "errors":[{"level":"warn","type":["PartialParsing",[]],"message":"Syntax error at line B.java:1","path":"B.java"}]}
EOF`, nil, "A.java", "B.java", "A.java:5 code/sleep-to-fix-race"},
		{&ESLint{}, `cat <<'EOF'
[{"filePath":"a.js","messages":[{"ruleId":"no-console","severity":1,"message":"x","line":2,"column":1}]},
 {"filePath":"b.js","messages":[{"ruleId":null,"fatal":true,"severity":2,"message":"Parsing error: Identifier expected.","line":1,"column":10}]}]
EOF
exit 1`, []string{"eslint.config.js"}, "a.js", "b.js", "a.js:2 code/debug-logging"},
		{&Ruff{}, `cat <<'EOF'
[{"code":"T201","message":"x","filename":"a.py","location":{"row":2,"column":1}},
 {"code":"invalid-syntax","message":"Expected a parameter","filename":"b.py","location":{"row":1,"column":12}}]
EOF`, nil, "a.py", "b.py", "a.py:2 code/debug-logging"},
	}
	for _, c := range cases {
		t.Run(c.adapter.Name(), func(t *testing.T) {
			bin, root := standIn(t, c.adapter.Bin(), c.script, c.files...)
			got, err := execute(c.adapter, bin, root, c.good, c.bad)
			if !reflect.DeepEqual(got, []string{c.want}) {
				t.Errorf("got %v, want the finding in the file that was read", got)
			}
			var unread *Unread
			if !errors.As(err, &unread) {
				t.Fatalf("got %v, want the unread file reported", err)
			}
			if _, ok := unread.Files[c.bad]; !ok || len(unread.Files) != 1 {
				t.Errorf("unread files are %v, want only %s", unread.Files, c.bad)
			}
		})
	}
}

// A file the linter did not read is one the native rules still have to answer
// for, so it must not be marked as covered.
func TestRunAllLeavesAnUnreadFileUncovered(t *testing.T) {
	bin, root := standIn(t, "ruff", `cat <<'EOF'
[{"code":"T201","message":"x","filename":"a.py","location":{"row":2,"column":1}},
 {"code":"invalid-syntax","message":"Expected a parameter","filename":"b.py","location":{"row":1,"column":12}}]
EOF`)
	toolchain := t.TempDir()
	if err := os.Mkdir(filepath.Join(toolchain, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(bin, filepath.Join(toolchain, "bin", "ruff")); err != nil {
		t.Fatal(err)
	}

	res := RunAll(context.Background(), Options{
		Root: root, Paths: []string{"a.py", "b.py"}, Cfg: config.Default(),
		Toolchain: NewToolchain(toolchain),
	})
	if got := res.CoveredBy("a.py"); !reflect.DeepEqual(got, []string{"ruff"}) {
		t.Errorf("a.py is covered by %v, want ruff", got)
	}
	if got := res.CoveredBy("b.py"); len(got) != 0 {
		t.Errorf("b.py is covered by %v, and ruff could not read it", got)
	}
	if len(res.Findings) != 1 || len(res.Errors) != 1 {
		t.Errorf("got %d findings and errors %v, want the one finding and the one complaint", len(res.Findings), res.Errors)
	}
	for _, st := range res.Statuses {
		if st.Name == "ruff" && (!st.Available || st.Reason != "") {
			t.Errorf("ruff ran and answered, but its status is %+v", st)
		}
	}
}

// A linter prints the path a file is really at. A root reached through a
// symlink must still lead back to the same repository-relative path, or every
// finding is filed under a file that is not in the scan.
func TestRelativeSeesThroughASymlinkedRoot(t *testing.T) {
	physical, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "checkout")
	if err := os.Symlink(physical, link); err != nil {
		t.Skip("cannot make a symlink here")
	}
	if got := relative(link, filepath.Join(physical, "pkg", "a.go")); got != "pkg/a.go" {
		t.Errorf("got %s, want pkg/a.go", got)
	}
}

// -W loses to an allow in the source and to -A warnings anywhere on the
// command line, and a lint that is mapped but never requested is a finding
// that cannot arrive.
func TestClippyForcesEveryLintItMaps(t *testing.T) {
	args := clippyArgs()
	forced := map[string]bool{}
	for i, arg := range args {
		switch arg {
		case "-W", "--warn":
			t.Errorf("%s %s can be silenced from the source", arg, args[i+1])
		case "--force-warn":
			forced[args[i+1]] = true
		case "warnings":
			if args[i-1] == "-A" {
				t.Error("-A warnings silences every lint that -W asks for")
			}
		}
	}
	for lint := range clippyInterest {
		if !forced[lint] {
			t.Errorf("%s is mapped and never requested", lint)
		}
	}
	for lint := range forced {
		if _, ok := clippyInterest[lint]; !ok {
			t.Errorf("%s is requested and then dropped", lint)
		}
	}
}

// A pack rule whose id does not lead back to the interest list is reported by
// semgrep and thrown away here, which nothing else would notice.
func TestSemgrepPackMapsOntoTheInterestList(t *testing.T) {
	var pack struct {
		Rules []struct {
			ID        string   `yaml:"id"`
			Languages []string `yaml:"languages"`
		} `yaml:"rules"`
	}
	if err := yaml.Unmarshal(semgrepRules, &pack); err != nil {
		t.Fatal(err)
	}

	asked := map[string]bool{}
	for _, rule := range pack.Rules {
		if len(rule.Languages) != 1 {
			t.Errorf("%s lists %v: one pattern that fails to parse in one language costs all of them", rule.ID, rule.Languages)
			continue
		}
		shared := sharedRule(rule.ID)
		if rule.ID != shared+"-"+rule.Languages[0] {
			t.Errorf("%s is written for %s, and its id should end in it", rule.ID, rule.Languages[0])
		}
		if _, ok := semgrepInterest[shared]; !ok {
			t.Errorf("%s maps to %s, which is not in the interest list", rule.ID, shared)
		}
		asked[shared] = true
	}

	var unasked []string
	for id := range semgrepInterest {
		if !asked[id] {
			unasked = append(unasked, id)
		}
	}
	sort.Strings(unasked)
	if len(unasked) > 0 {
		t.Errorf("in the interest list with no rule in the pack: %v", unasked)
	}
}
