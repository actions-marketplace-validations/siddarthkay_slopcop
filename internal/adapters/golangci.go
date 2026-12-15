package adapters

import (
	"context"
	_ "embed"
	"strings"

	"github.com/siddarthkay/slopcop/internal/finding"
)

//go:embed embed/golangci-v2.yaml
var golangciConfigV2 []byte

//go:embed embed/golangci.yaml
var golangciConfigV1 []byte

// GolangCI delegates Go structure to golangci-lint, which reads the code with
// a parser and a type checker. Everything it reports that is not about slop is
// dropped: SlopCop is not here to relitigate a repository's own style CI.
type GolangCI struct{}

func (*GolangCI) Name() string { return "golangci-lint" }
func (*GolangCI) Bin() string  { return "golangci-lint" }

func (*GolangCI) Owns(paths []string) []string { return filterExt(paths, "go") }

func (*GolangCI) Ready(root string) (bool, string) {
	if !exists(root, "go.mod", "go.work") {
		return false, "no go.mod or go.work at the repository root"
	}
	return true, ""
}

// golangciInterest is the subset of golangci-lint's opinions SlopCop asked for,
// restated in its own vocabulary so a finding reads the same whoever found it.
var golangciInterest = Interest{
	"gocognit":     {ID: "shape/complex-function", Severity: finding.Warn, Message: "Function is too hard to hold in your head. Split it."},
	"gocyclo":      {ID: "shape/complex-function", Severity: finding.Warn, Message: "Too many paths through this function. Split it."},
	"funlen":       {ID: "shape/long-function", Severity: finding.Warn, Message: "Function is too long to review in one pass. Split it."},
	"nestif":       {ID: "shape/deep-nesting", Severity: finding.Warn, Message: "Branching nests too deep. Return early or extract a function."},
	"dupl":         {ID: "shape/duplicate-block", Severity: finding.Warn, Message: "This block already exists elsewhere. Call it instead of repeating it."},
	"godox":        {ID: "comment/todo-unowned", Severity: finding.Warn, Message: "TODO left behind. Link an issue or do it."},
	"gocritic":     {ID: "structure/not-simplest-form", Severity: finding.Warn},
	"revive":       {ID: "structure/not-simplest-form", Severity: finding.Warn},
	"unparam":      {ID: "structure/dead-parameter", Severity: finding.Warn, Message: "Parameter is always the same value. Delete it."},
	"errcheck":     {ID: "code/ignored-error", Severity: finding.Warn, Message: "Error not checked. Handle it or say why in a comment."},
	"nilerr":       {ID: "code/swallowed-error", Severity: finding.Error, Message: "Error checked, then nil returned. The caller will never know."},
	"wastedassign": {ID: "code/dead-assignment", Severity: finding.Warn, Message: "Value assigned and never read."},
	"ineffassign":  {ID: "code/dead-assignment", Severity: finding.Warn, Message: "Value assigned and never read."},
}

// gocriticSlop and reviveSlop narrow the two general-purpose linters down to the
// checks that are about slop. Both report dozens of things; most of them are a
// repository's own business.
var gocriticSlop = map[string]string{
	"commentedOutCode":   "Commented-out code. Git remembers it. Delete it.",
	"commentedOutImport": "Commented-out import. Delete it.",
	"ifElseChain":        "if/else chain. Use a switch.",
	"singleCaseSwitch":   "Switch with one case. Use an if.",
	"unnecessaryBlock":   "Block that does nothing. Delete the braces.",
	"unnecessaryDefer":   "defer on the last statement of a function. Call it directly.",
	"nestingReduce":      "Nesting can be reduced by returning early.",
	"emptyStringTest":    "Comparing to \"\". Use len(s) == 0 or the other way round, once.",
	"deferUnlambda":      "defer wrapping a call that needs no closure.",
	"typeSwitchVar":      "Type switch that rebinds nothing. Simplify it.",
	"paramTypeCombine":   "Repeated parameter types. Combine them.",
}

var reviveSlop = map[string]string{
	"early-return":           "Invert the condition and return early.",
	"indent-error-flow":      "else after return. Drop the else and unindent the body.",
	"superfluous-else":       "else after a terminating branch. Drop it.",
	"bool-literal-in-expr":   "Comparing to a boolean literal. Use the expression itself.",
	"unnecessary-stmt":       "Statement that does nothing.",
	"empty-block":            "Empty block. Handle the case or delete it.",
	"unreachable-code":       "Unreachable code. Delete it.",
	"argument-limit":         "Too many parameters. Pass a struct.",
	"function-result-limit":  "Too many return values. Return a struct.",
	"flag-parameter":         "Boolean parameter that switches behaviour. Split the function.",
	"confusing-naming":       "Two functions whose names differ only by case.",
	"max-public-structs":     "Too many exported types in one package. Split it.",
	"redundant-import-alias": "Import alias that matches the package name. Drop it.",
}

// golangciIssue is the shape both the v1 and v2 JSON reports share.
type golangciIssue struct {
	FromLinter string `json:"FromLinter"`
	Text       string `json:"Text"`
	Pos        struct {
		Filename string `json:"Filename"`
		Line     int    `json:"Line"`
		Column   int    `json:"Column"`
	} `json:"Pos"`
	SourceLines []string `json:"SourceLines"`
}

type golangciReport struct {
	Issues []golangciIssue `json:"Issues"`
}

func (g *GolangCI) Execute(ctx context.Context, r Run) ([]finding.Finding, error) {
	// golangci-lint v2 changed both the config schema and the output flag, and
	// the two versions are still both in use. Trying v2 and falling back beats
	// parsing a version string and guessing what the next release calls things.
	//
	// Absolute paths, because v2 otherwise reports each issue relative to its
	// own package directory and a repository-relative path is what everything
	// downstream is keyed on. v1 has no such flag and is relative to the root.
	out, err := g.run(ctx, r, golangciConfigV2, "--output.json.path", "stdout", "--path-mode", "abs")
	if err != nil || !looksLikeJSON(out) {
		out, err = g.run(ctx, r, golangciConfigV1, "--out-format", "json")
		if err != nil {
			return nil, err
		}
	}

	var report golangciReport
	if err := decodeFirstJSON(out, &report); err != nil {
		return nil, err
	}

	wanted := make(map[string]bool, len(r.Paths))
	for _, p := range r.Paths {
		wanted[p] = true
	}

	var found []finding.Finding
	for _, issue := range report.Issues {
		path := relative(r.Root, issue.Pos.Filename)
		if !wanted[path] {
			continue
		}
		text, ok := narrow(issue.FromLinter, issue.Text)
		if !ok {
			continue
		}
		snippet := ""
		if len(issue.SourceLines) > 0 {
			snippet = strings.TrimSpace(issue.SourceLines[0])
		}
		f, ok := emit(golangciInterest, r.Cfg, g.Name(), issue.FromLinter,
			path, issue.Pos.Line, issue.Pos.Column, text, snippet)
		if ok {
			found = append(found, f)
		}
	}
	return found, nil
}

// run invokes golangci-lint with a configuration SlopCop supplies, so the
// answer does not depend on what the repository has enabled for itself.
func (g *GolangCI) run(ctx context.Context, r Run, config []byte, flags ...string) ([]byte, error) {
	cfgPath, cleanup, err := writeTemp("slopcop-golangci-*.yaml", config)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	args := append([]string{"run", "--config", cfgPath, "--issues-exit-code", "0"}, flags...)
	return output(ctx, r.Root, r.Bin, append(args, "./...")...)
}

// narrow filters the two general-purpose linters down to their slop checks and
// rewrites the message. golangci-lint reports the sub-check in the text, as
// "checkName: the message", so that prefix is the key.
func narrow(linter, text string) (string, bool) {
	table := map[string]string(nil)
	switch linter {
	case "gocritic":
		table = gocriticSlop
	case "revive":
		table = reviveSlop
	default:
		return text, true
	}
	name, rest, found := strings.Cut(text, ":")
	if !found {
		return "", false
	}
	msg, ok := table[strings.TrimSpace(name)]
	if !ok {
		return "", false
	}
	if msg == "" {
		return strings.TrimSpace(rest), true
	}
	return msg, true
}

func looksLikeJSON(b []byte) bool { return len(trimToJSON(b)) > 0 }

// trimToJSON drops anything a tool printed before its JSON document. Linters
// warn on stdout more often than they should.
func trimToJSON(b []byte) []byte {
	for i, c := range b {
		if c == '{' || c == '[' {
			return b[i:]
		}
	}
	return nil
}
