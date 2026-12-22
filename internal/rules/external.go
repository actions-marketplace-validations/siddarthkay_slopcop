package rules

import "github.com/siddarthkay/slopcop/internal/finding"

// External rules are the ids that adapters and the Go AST analyser produce.
// They have no pattern here, because the finding comes from a real parser
// somewhere else, but they are registered all the same so that
// `slopcop rules` lists them, `disable` accepts them, and a typo in a config
// file is still an error rather than a line that quietly does nothing.
//
// The id is the SlopCop-facing name, shared across every language. Turning off
// "shape/complex-function" turns it off for Go, Python, JavaScript and Rust at
// once, which is the point: a policy is about the organisation, not about
// whichever linter happened to notice.
var externalRules = []ExternalRule{
	{"shape/complex-function", finding.Warn,
		"A function with too many paths through it to hold in your head.",
		[]string{"golangci-lint", "ruff", "eslint", "clippy"}},
	{"shape/duplicate-block", finding.Warn,
		"The same block of code, written more than once.",
		[]string{"golangci-lint", "eslint", "clippy"}},
	{"structure/not-simplest-form", finding.Warn,
		"Code that says what it says the long way round.",
		[]string{"golangci-lint", "ruff", "eslint", "clippy"}},
	{"structure/dead-parameter", finding.Warn,
		"A parameter nothing reads, or that is always the same value.",
		[]string{"golangci-lint", "ruff"}},
	{"structure/duplicate-condition", finding.Error,
		"The same condition tested twice, so one branch can never run.",
		[]string{"golangci-lint", "ruff", "eslint"}},
	{"structure/stuttering-name", finding.Info,
		"A name that repeats its package, so callers read the word twice.",
		[]string{"go/ast"}},
	{"structure/empty-function", finding.Info,
		"A function declared and never written.",
		[]string{"go/ast", "eslint"}},
	{"code/swallowed-error", finding.Error,
		"An error checked and then discarded, so the caller never learns of it.",
		[]string{"golangci-lint"}},
	{"code/ignored-error", finding.Warn,
		"An error nobody looked at.",
		[]string{"golangci-lint"}},
	{"code/panic-as-control-flow", finding.Info,
		"A panic where an error would do.",
		[]string{"clippy"}},
	{"code/dead-assignment", finding.Warn,
		"A value assigned and never read.",
		[]string{"golangci-lint"}},
	{"artifact/blanket-suppression", finding.Warn,
		"A suppression that names no rule, so it silences every check there is.",
		[]string{"golangci-lint", "ruff", "eslint"}},
	{"artifact/unused-suppression", finding.Info,
		"A suppression for a rule that reports nothing where it sits.",
		[]string{"ruff", "eslint"}},
}

// Scope is how far from the lines a change added one of its findings may sit
// and still be about that change.
type Scope int

const (
	// ScopeLine is a finding about the line it is on. On a line the change did
	// not add, it is somebody else's.
	ScopeLine Scope = iota
	// ScopeFile is a finding the change can cause on a line it never touched.
	// It is reported from anywhere in a file the change edited, which also
	// brings up the ones that were there before.
	ScopeFile
)

// fileScoped are the rules judged over a whole changed file. A parameter stops
// being read when its last use is deleted, and the finding lands on the
// signature. A suppression goes stale the same way, and one that names no rule
// was written last year and hides what is added under it today.
var fileScoped = map[string]bool{
	"structure/dead-parameter":     true,
	"artifact/blanket-suppression": true,
	"artifact/unused-suppression":  true,
}

// ScopeOf is the scope a rule's findings are filtered to when a change, and
// not a whole tree, is being judged.
func ScopeOf(ruleID string) Scope {
	if fileScoped[ruleID] {
		return ScopeFile
	}
	return ScopeLine
}

// ExternalRule documents an id produced outside the native engine.
type ExternalRule struct {
	ID       string
	Severity finding.Severity
	Message  string
	Sources  []string
}

// External returns the documented external rules.
func External() []ExternalRule { return externalRules }
