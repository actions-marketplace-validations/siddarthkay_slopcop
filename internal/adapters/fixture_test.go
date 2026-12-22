package adapters

import (
	"bufio"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/siddarthkay/slopcop/internal/config"
	"github.com/siddarthkay/slopcop/internal/finding"
)

// The tests in this file run the real linters over testdata/fixtures. Every
// adapter here has at some point returned nothing at all without anything
// noticing, because the only thing ever run against it was a shell script
// standing in for the linter.
//
// A fixture line ending in "want: some/rule" must be reported as that rule on
// that line. A finding with no marker fails the test just as a marker with no
// finding does.

var wantRe = regexp.MustCompile(`want:((?: [a-z]+/[a-z0-9-]+)+)`)

// linter finds a real tool, or skips the test. CI sets SLOPCOP_REQUIRE_LINTERS,
// where a missing linter is a failure: a fixture nothing ran proves nothing.
func linter(t *testing.T, bin string, probe ...string) string {
	t.Helper()
	path, err := NewToolchain("").Look(bin)
	if err == nil && len(probe) > 0 {
		err = exec.Command(path, probe...).Run()
	}
	if err != nil {
		missing(t, strings.TrimSpace(bin+" "+strings.Join(probe, " ")))
	}
	return path
}

func missing(t *testing.T, what string) {
	t.Helper()
	if os.Getenv("SLOPCOP_REQUIRE_LINTERS") != "" {
		t.Fatalf("%s does not run here, and SLOPCOP_REQUIRE_LINTERS says it must", what)
	}
	t.Skipf("%s does not run here", what)
}

// shippedESLint is the adapter as the toolchain sets it up: the embedded
// config, in a directory whose node_modules has the plugins it imports.
// Eslint resolves a plugin from where the config is, so the config under test
// is laid down beside a link to the modules eslint itself was installed with.
func shippedESLint(t *testing.T, bin string) *ESLint {
	t.Helper()
	modules, err := filepath.EvalSymlinks(bin)
	for err == nil && filepath.Base(modules) != "node_modules" {
		if parent := filepath.Dir(modules); parent != modules {
			modules = parent
			continue
		}
		err = os.ErrNotExist
	}
	if err == nil {
		_, err = os.Stat(filepath.Join(modules, "eslint-plugin-sonarjs"))
	}
	if err != nil {
		missing(t, "eslint with the plugins SlopCop's config imports")
	}

	dir := t.TempDir()
	if err := os.Symlink(modules, filepath.Join(dir, "node_modules")); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, ESLintConfigName)
	if err := os.WriteFile(config, eslintConfig, 0o644); err != nil {
		t.Fatal(err)
	}
	return &ESLint{configPath: config, ownConfig: true}
}

// checkout copies a fixture to somewhere a linter may write, and lists the
// files in it with the given extensions.
func checkout(t *testing.T, fixture, into string, exts ...string) []string {
	t.Helper()
	if err := os.CopyFS(into, os.DirFS(filepath.Join("testdata", "fixtures", fixture))); err != nil {
		t.Fatal(err)
	}
	var paths []string
	err := filepath.WalkDir(into, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(into, path)
		if err != nil {
			return err
		}
		paths = append(paths, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return filterExt(paths, exts...)
}

func wanted(t *testing.T, root string, paths []string) []string {
	t.Helper()
	var want []string
	for _, path := range paths {
		f, err := os.Open(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		lines := bufio.NewScanner(f)
		for n := 1; lines.Scan(); n++ {
			m := wantRe.FindStringSubmatch(lines.Text())
			if m == nil {
				continue
			}
			for _, rule := range strings.Fields(m[1]) {
				want = append(want, fmt.Sprintf("%s:%d %s", path, n, rule))
			}
		}
		f.Close()
		if err := lines.Err(); err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(want)
	return want
}

// reported flattens findings to the same form, once each: two linter checks
// that map onto one rule on one line are one answer.
func reported(found []finding.Finding) []string {
	seen := map[string]bool{}
	var got []string
	for _, f := range found {
		key := fmt.Sprintf("%s:%d %s", f.Path, f.Line, f.RuleID)
		if !seen[key] {
			seen[key] = true
			got = append(got, key)
		}
	}
	sort.Strings(got)
	return got
}

func compare(t *testing.T, got, want []string) {
	t.Helper()
	in := func(list []string, s string) bool {
		i := sort.SearchStrings(list, s)
		return i < len(list) && list[i] == s
	}
	for _, w := range want {
		if !in(got, w) {
			t.Errorf("not reported: %s", w)
		}
	}
	for _, g := range got {
		if !in(want, g) {
			t.Errorf("reported with no marker: %s", g)
		}
	}
}

func lintFixture(t *testing.T, a Adapter, bin, root string, paths []string) []finding.Finding {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	found, err := a.Execute(ctx, Run{Root: root, Bin: bin, Paths: paths, Cfg: config.Default()})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// The fixture is a crate that denies warnings, allows one of the lints in the
// source and raises a threshold in its own clippy.toml. Each of those once
// stood between the adapter and an answer.
func TestClippyFixture(t *testing.T) {
	bin := linter(t, "cargo", "clippy", "--version")
	root := t.TempDir()
	paths := checkout(t, "clippy", root, "rs")
	compare(t, reported(lintFixture(t, &Clippy{}, bin, root, paths)), wanted(t, root, paths))
}

func TestRuffFixture(t *testing.T) {
	bin := linter(t, "ruff")
	root := t.TempDir()
	paths := checkout(t, "ruff", root, "py")
	compare(t, reported(lintFixture(t, &Ruff{}, bin, root, paths)), wanted(t, root, paths))
}

func TestESLintFixture(t *testing.T) {
	bin := linter(t, "eslint")
	root := t.TempDir()
	paths := checkout(t, "eslint", root, "js")
	compare(t, reported(lintFixture(t, shippedESLint(t, bin), bin, root, paths)), wanted(t, root, paths))
}

// The checkout sits under a directory with "vendor" in its name. golangci-lint
// used to match its exclusions against that whole path and report nothing.
func TestGolangCIFixture(t *testing.T) {
	bin := linter(t, "golangci-lint")
	root := filepath.Join(t.TempDir(), "vendor-tools", "checkout")
	paths := checkout(t, "golangci", root, "go")
	compare(t, reported(lintFixture(t, &GolangCI{}, bin, root, paths)), wanted(t, root, paths))
}

func TestSemgrepFixture(t *testing.T) {
	bin := linter(t, "semgrep")
	root := t.TempDir()
	a := &Semgrep{}
	paths := a.Owns(checkout(t, "semgrep", root, "java", "kt", "scala", "cs", "swift", "rb", "php", "c", "cpp"))
	found := lintFixture(t, a, bin, root, paths)

	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			var here []finding.Finding
			for _, f := range found {
				if f.Path == path {
					here = append(here, f)
				}
			}
			want := wanted(t, root, []string{path})
			if len(want) == 0 {
				t.Fatal("the fixture asks for nothing, so it proves nothing")
			}
			compare(t, reported(here), want)
		})
	}
}

// A pattern that does not parse in the language its rule names takes the rule
// with it, and semgrep says so only to somebody who asks.
func TestSemgrepPackValidates(t *testing.T) {
	bin := linter(t, "semgrep")
	pack, cleanup, err := writeTemp("slopcop-semgrep-*.yaml", semgrepRules)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	out, err := exec.Command(bin, "--validate", "--metrics", "off", "--disable-version-check", "--config", pack).CombinedOutput()
	if err != nil {
		t.Fatalf("semgrep --validate: %v\n%s", err, out)
	}
}
