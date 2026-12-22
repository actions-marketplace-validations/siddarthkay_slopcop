package config

import (
	"testing"

	"github.com/siddarthkay/slopcop/internal/finding"
)

// A rule with no configuration at all must run. This is the regression test for
// the mistake of treating "no severity recorded" as "severity off", which
// disabled every rule in the registry and made every scan report clean.
func TestRuleWithNoConfigurationRuns(t *testing.T) {
	cfg := Default()
	if !cfg.Enabled("main.go", "prose/emoji") {
		t.Fatal("a rule nobody configured should run")
	}
	if got := cfg.Severity("main.go", "prose/emoji", finding.Warn); got != finding.Warn {
		t.Errorf("severity is %s, want the rule's own default warn", got)
	}
}

func TestDisable(t *testing.T) {
	cfg := MustResolve(File{Disable: []string{"prose/emoji", "code/*"}})

	if cfg.Enabled("a.go", "prose/emoji") {
		t.Error("an explicitly disabled rule ran")
	}
	if cfg.Enabled("a.go", "code/debug-logging") {
		t.Error("a rule disabled by glob ran")
	}
	if !cfg.Enabled("a.go", "comment/banner") {
		t.Error("an unrelated rule was disabled")
	}
}

func TestSeverityOverride(t *testing.T) {
	cfg := MustResolve(File{Severity: map[string]string{
		"prose/emoji":       "error",
		"code/debug-loggin": "off",
	}})

	if got := cfg.Severity("a.go", "prose/emoji", finding.Warn); got != finding.Error {
		t.Errorf("severity is %s, want error", got)
	}
	if cfg.Enabled("a.go", "code/debug-loggin") {
		t.Error("a rule set to off still ran")
	}
}

func TestOverridesApplyByPathAndLastWins(t *testing.T) {
	cfg := MustResolve(File{
		Overrides: []Override{
			{Paths: []string{"test/**"}, Disable: []string{"comment/redundant"}},
			{Paths: []string{"test/keep/**"}, Severity: map[string]string{"comment/redundant": "info"}},
		},
	})

	if cfg.Enabled("test/thing_test.go", "comment/redundant") {
		t.Error("the override did not disable the rule under test/")
	}
	if !cfg.Enabled("src/thing.go", "comment/redundant") {
		t.Error("the override leaked outside its paths")
	}
	if got := cfg.Severity("test/keep/a.go", "comment/redundant", finding.Warn); got != finding.Info {
		t.Errorf("the later override did not win: got %s, want info", got)
	}
}

func TestIgnoreAndUnignore(t *testing.T) {
	cfg := MustResolve(File{
		Ignore:   []string{"docs/**"},
		Unignore: []string{"vendor/ours/**"},
	})

	for _, path := range []string{
		"node_modules/x/index.js", "a/b/dist/main.js", "docs/guide.md", "api.pb.go",
	} {
		if !cfg.Ignored(path) {
			t.Errorf("%s should be ignored", path)
		}
	}
	if cfg.Ignored("vendor/ours/lib.go") {
		t.Error("unignore did not take a path back out")
	}
	if cfg.Ignored("internal/engine/engine.go") {
		t.Error("ordinary source was ignored")
	}
}

func TestFailOn(t *testing.T) {
	cases := []struct {
		failOn string
		counts finding.Counts
		want   bool
	}{
		{"", finding.Counts{Error: 1}, true},
		{"", finding.Counts{Warn: 9}, false},
		{"warn", finding.Counts{Warn: 1}, true},
		{"info", finding.Counts{Info: 1}, true},
		{"never", finding.Counts{Error: 99}, false},
	}
	for _, tc := range cases {
		cfg := MustResolve(File{FailOn: tc.failOn})
		if got := cfg.Fails(tc.counts); got != tc.want {
			t.Errorf("failOn=%q counts=%+v: got %v, want %v", tc.failOn, tc.counts, got, tc.want)
		}
	}
}

func TestParseYAMLAndJSON(t *testing.T) {
	yamlCfg, err := Parse([]byte("failOn: warn\ndisable:\n  - prose/emoji\n"), ".slopcop.yaml")
	if err != nil {
		t.Fatalf("yaml: %v", err)
	}
	jsonCfg, err := Parse([]byte(`{"failOn":"warn","disable":["prose/emoji"]}`), ".slopcop.json")
	if err != nil {
		t.Fatalf("json: %v", err)
	}
	if yamlCfg.FailOn != jsonCfg.FailOn || yamlCfg.Enabled("a", "prose/emoji") != jsonCfg.Enabled("a", "prose/emoji") {
		t.Error("the same policy in yaml and json resolved differently")
	}
}

func TestBadSeverityIsAnError(t *testing.T) {
	if _, err := Parse([]byte(`{"failOn":"loud"}`), ".slopcop.json"); err == nil {
		t.Error("an unknown failOn was accepted")
	}
}

func TestUnknownRulesAreReported(t *testing.T) {
	cfg := MustResolve(File{
		Disable:  []string{"prose/emoji", "prose/no-such-rule", "code/*"},
		Severity: map[string]string{"also/missing": "info"},
	})
	known := func(id string) bool { return id == "prose/emoji" }

	unknown := cfg.UnknownRules(known)
	if len(unknown) != 2 {
		t.Fatalf("got %v, want the two ids that do not exist", unknown)
	}
}

func TestAdapterSelection(t *testing.T) {
	only := MustResolve(File{Adapters: Adapters{Only: []string{"ruff"}}})
	if !only.AdapterEnabled("ruff") || only.AdapterEnabled("eslint") {
		t.Error("only did not restrict the adapter set")
	}

	off := MustResolve(File{Adapters: Adapters{Disable: []string{"clippy"}}})
	if off.AdapterEnabled("clippy") || !off.AdapterEnabled("ruff") {
		t.Error("disable did not remove exactly one adapter")
	}
}

// A repository's AI policy decides how an attribution is reported. With none
// stated the rules keep their own defaults, and a severity named in the config
// outranks the policy.
func TestAIDisclosurePolicySetsTheAttributionSeverities(t *testing.T) {
	const trailer, signature = "artifact/ai-disclosure", "pr/ai-attribution"

	unset := Default()
	if got := unset.Severity("a.go", trailer, finding.Info); got != finding.Info || !unset.Enabled("a.go", trailer) {
		t.Errorf("with no policy the trailer rule is %s, want its own default", got)
	}

	for _, policy := range []string{"required", "allowed"} {
		cfg := MustResolve(File{AIDisclosure: policy})
		if cfg.Enabled("a.go", trailer) {
			t.Errorf("%s: a trailer is what the policy asks for, and it was reported", policy)
		}
		if got := cfg.Severity("a.go", signature, finding.Warn); got != finding.Info {
			t.Errorf("%s: a tool signature is %s, want info", policy, got)
		}
	}

	forbidden := MustResolve(File{AIDisclosure: "forbidden"})
	for _, rule := range []string{trailer, signature, "artifact/ai-attribution"} {
		if got := forbidden.Severity("a.go", rule, finding.Info); got != finding.Error {
			t.Errorf("forbidden: %s is %s, want error", rule, got)
		}
	}

	named := MustResolve(File{AIDisclosure: "forbidden", Severity: map[string]string{trailer: "warn"}})
	if got := named.Severity("a.go", trailer, finding.Info); got != finding.Warn {
		t.Errorf("a severity set by name is %s, want it to outrank the policy", got)
	}

	if _, err := Resolve(File{AIDisclosure: "sometimes"}); err == nil {
		t.Error("a policy that is none of the three was accepted")
	}
}
