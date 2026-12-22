package adapters

import (
	"context"
	_ "embed"
	"fmt"
	"path"
	"path/filepath"
	"sort"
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

func (*GolangCI) Ready(root string, owned []string) (bool, string) {
	if len(goModules(root, owned)) == 0 {
		return false, "no go.mod above any Go file"
	}
	return true, ""
}

// goModules finds the module each file belongs to, as directories relative to
// the root. golangci-lint answers for one module at a time, and plenty of
// repositories keep theirs in a subdirectory.
func goModules(root string, paths []string) []string {
	seen := map[string]bool{}
	var modules []string
	for _, p := range paths {
		for dir := path.Dir(p); ; dir = path.Dir(dir) {
			if exists(filepath.Join(root, dir), "go.mod") {
				if !seen[dir] {
					seen[dir] = true
					modules = append(modules, dir)
				}
				break
			}
			if dir == "." || dir == "/" {
				break
			}
		}
	}
	sort.Strings(modules)
	return modules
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

	"gocritic/dupBranchBody": {ID: "shape/duplicate-block", Severity: finding.Warn, Message: "Two branches with the same body. Combine them."},
	"gocritic/dupSubExpr":    {ID: "structure/duplicate-condition", Severity: finding.Warn, Message: "The same expression on both sides of an operator. One side is a mistake."},
	"gocritic/unlambda":      {ID: "structure/passthrough-wrapper", Severity: finding.Info, Message: "Function literal that only forwards. Pass the function."},

	"nolintlint/specific":    {ID: "artifact/blanket-suppression", Severity: finding.Warn, Message: "//nolint that names no linter silences all of them. Name the one it is for."},
	"nolintlint/explanation": {ID: "artifact/lint-suppressed-silently", Severity: finding.Warn, Message: "Linter silenced with no reason. Say why on the same line."},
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
	Report struct {
		Error string `json:"Error"`
	} `json:"Report"`
}

func (g *GolangCI) Execute(ctx context.Context, r Run) ([]finding.Finding, error) {
	var found []finding.Finding
	for _, module := range goModules(r.Root, r.Paths) {
		issues, err := g.lintModule(ctx, r, filepath.Join(r.Root, module))
		if err != nil {
			return nil, fmt.Errorf("module %s: %w", module, err)
		}
		found = append(found, issues...)
	}
	return found, nil
}

func (g *GolangCI) lintModule(ctx context.Context, r Run, dir string) ([]finding.Finding, error) {
	// golangci-lint v2 changed both the config schema and the output flag, and
	// the two versions are still both in use. Trying v2 and falling back beats
	// parsing a version string and guessing what the next release calls things.
	//
	// Absolute paths, because v2 otherwise reports each issue relative to its
	// own package directory and a repository-relative path is what everything
	// downstream is keyed on. v1 has no such flag and is relative to the module.
	out, err := g.run(ctx, r.Bin, dir, golangciConfigV2, "--output.json.path", "stdout", "--path-mode", "abs")
	if err != nil || !looksLikeJSON(out) {
		v2Err := err
		out, err = g.run(ctx, r.Bin, dir, golangciConfigV1, "--out-format", "json")
		// v2 rejecting v1's flag says only that this is v2, and would bury the
		// reason the first attempt failed.
		if err != nil && v2Err != nil && strings.Contains(err.Error(), "unknown flag: --out-format") {
			return nil, v2Err
		}
		if err != nil {
			return nil, err
		}
	}

	var report golangciReport
	if err := decodeFirstJSON(out, &report); err != nil {
		return nil, err
	}
	if report.Report.Error != "" {
		return nil, fmt.Errorf("golangci-lint reported an error: %s", clip(report.Report.Error))
	}

	// Code that does not compile here gets no answer from the other linters,
	// and "no findings" would be a lie about a module nobody could read.
	for _, issue := range report.Issues {
		if issue.FromLinter == "typecheck" {
			return nil, fmt.Errorf("the code does not compile here, so nothing was linted: %s", issue.Text)
		}
	}

	wanted := make(map[string]bool, len(r.Paths))
	for _, p := range r.Paths {
		wanted[p] = true
	}

	var found []finding.Finding
	for _, issue := range report.Issues {
		file := issue.Pos.Filename
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
		path := relative(r.Root, file)
		if !wanted[path] {
			continue
		}
		linter := interestKey(issue.FromLinter, issue.Text)
		text, ok := narrow(linter, issue.Text)
		if !ok {
			continue
		}
		snippet := ""
		if len(issue.SourceLines) > 0 {
			snippet = strings.TrimSpace(issue.SourceLines[0])
		}
		f, ok := emit(golangciInterest, r.Cfg, g.Name(), linter,
			path, issue.Pos.Line, issue.Pos.Column, text, snippet)
		if ok {
			found = append(found, f)
		}
	}
	return found, nil
}

// run invokes golangci-lint with a configuration SlopCop supplies, so the
// answer does not depend on what the repository has enabled for itself.
func (g *GolangCI) run(ctx context.Context, bin, dir string, config []byte, flags ...string) ([]byte, error) {
	cfgPath, cleanup, err := writeTemp("slopcop-golangci-*.yaml", config)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	// With the issues status forced to zero, any other status is a run that
	// did not finish: a bad flag, a timeout, a linter that could not load.
	args := append([]string{"run", "--config", cfgPath, "--issues-exit-code", "0"}, flags...)
	return invoke(ctx, invocation{Dir: dir, Bin: bin, Args: append(args, "./...")})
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

// interestKey picks the interest entry an issue is looked up under. A linter is
// one entry unless one of its checks answers a different question from the
// rest, and then that check has an entry of its own, as "linter/check".
func interestKey(linter, text string) string {
	if linter == "nolintlint" {
		return nolintCheck(text)
	}
	if check, _, found := strings.Cut(text, ":"); found {
		key := linter + "/" + strings.TrimSpace(check)
		if _, own := golangciInterest[key]; own {
			return key
		}
	}
	return linter
}

// nolintCheck names which of nolintlint's complaints this is, as a key into the
// interest list. It makes several, tells them apart only in prose, and two of
// them are SlopCop's business: a directive that names no linter, and one that
// gives no reason. The rest are about spacing.
func nolintCheck(text string) string {
	switch {
	case strings.Contains(text, "should mention specific linter"):
		return "nolintlint/specific"
	case strings.Contains(text, "should provide explanation"):
		return "nolintlint/explanation"
	}
	return "nolintlint"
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
