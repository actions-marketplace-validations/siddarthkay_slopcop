package adapters

import (
	"context"
	_ "embed"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/siddarthkay/slopcop/internal/finding"
)

//go:embed embed/eslint.config.mjs
var eslintConfig []byte

// ESLint covers JavaScript and TypeScript.
//
// It is the awkward adapter, because eslint resolves its plugins relative to
// wherever its config lives rather than to itself. SlopCop therefore prefers a
// config shipped with the pinned toolchain — the nix shell and the container
// image both place one, next to a node_modules that has the plugins — and falls
// back to the repository's own eslint config when there is no toolchain. In
// that fallback the interest list still applies, so a repo whose config does
// not enable these rules simply contributes nothing here and its files stay
// with the native rules.
type ESLint struct {
	// configPath is decided in Ready and used in Execute.
	configPath string
	ownConfig  bool
}

func (*ESLint) Name() string { return "eslint" }
func (*ESLint) Bin() string  { return "eslint" }

func (*ESLint) Owns(paths []string) []string {
	return filterExt(paths, "js", "jsx", "mjs", "cjs", "ts", "tsx", "mts", "cts")
}

// eslintConfigNames are the flat and legacy config file names, newest first.
var eslintConfigNames = []string{
	"eslint.config.js", "eslint.config.mjs", "eslint.config.cjs", "eslint.config.ts",
	".eslintrc.js", ".eslintrc.cjs", ".eslintrc.json", ".eslintrc.yaml", ".eslintrc.yml",
}

func (e *ESLint) Ready(root string, _ []string) (bool, string) {
	// A config shipped with the toolchain is the deterministic path: same rules
	// for every repository, plugins resolvable without the repo installing them.
	if shipped := os.Getenv("SLOPCOP_ESLINT_CONFIG"); shipped != "" {
		if _, err := os.Stat(shipped); err == nil {
			e.configPath, e.ownConfig = shipped, true
			return true, ""
		}
	}
	if dir := os.Getenv("SLOPCOP_TOOLCHAIN"); dir != "" {
		shipped := filepath.Join(dir, "share", "slopcop", "eslint.config.mjs")
		if _, err := os.Stat(shipped); err == nil {
			e.configPath, e.ownConfig = shipped, true
			return true, ""
		}
	}
	for _, name := range eslintConfigNames {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			e.configPath, e.ownConfig = "", false
			return true, ""
		}
	}
	return false, "no eslint config in the repository and none shipped with the toolchain; " +
		"set SLOPCOP_ESLINT_CONFIG or use the slopcop container image"
}

var eslintInterest = Interest{
	"complexity":             {ID: "shape/complex-function", Severity: finding.Warn, Message: "Function is too hard to hold in your head. Split it."},
	"max-depth":              {ID: "shape/deep-nesting", Severity: finding.Warn, Message: "Branching nests too deep. Return early or extract a function."},
	"max-params":             {ID: "structure/too-many-params", Severity: finding.Warn, Message: "Too many parameters. Pass one object, or split the function."},
	"max-lines-per-function": {ID: "shape/long-function", Severity: finding.Warn, Message: "Function is too long to review in one pass. Split it."},
	"max-nested-callbacks":   {ID: "shape/deep-nesting", Severity: finding.Warn, Message: "Callbacks nested too deep. Name the steps."},
	"no-else-return":         {ID: "structure/else-after-return", Severity: finding.Warn, Message: "else after return. Drop the else and unindent the body."},
	"no-lonely-if":           {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "Lone if inside an else. Use else if."},
	"no-unneeded-ternary":    {ID: "structure/redundant-boolean", Severity: finding.Warn, Message: "Ternary that returns a boolean. Use the condition."},
	"no-nested-ternary":      {ID: "code/nested-ternary", Severity: finding.Warn, Message: "Nested ternary. Use if/else."},
	"no-useless-return":      {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "return that returns nothing at the end of a function. Delete it."},
	"no-useless-rename":      {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "Rename to the same name. Delete it."},
	"no-useless-concat":      {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "Two literals concatenated. Write one."},
	"no-useless-constructor": {ID: "structure/empty-constructor", Severity: finding.Warn, Message: "Constructor that does nothing. Delete it."},
	"no-empty":               {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "Empty block. Handle the case or delete it."},
	eslintEmptyCatch:         {ID: "code/empty-catch", Severity: finding.Error, Message: "Empty catch. Handle the error or let it propagate."},
	"no-empty-function":      {ID: "structure/empty-function", Severity: finding.Warn, Message: "Empty function body. Implement it or delete it."},
	"no-useless-catch":       {ID: "code/pointless-rethrow", Severity: finding.Warn, Message: "try/catch that only rethrows. Delete the try/catch."},
	"no-console":             {ID: "code/debug-logging", Severity: finding.Warn, Message: "console left in. Remove it or use the logger."},
	"no-debugger":            {ID: "code/debug-logging", Severity: finding.Error, Message: "debugger statement. Remove it."},
	"no-warning-comments":    {ID: "comment/todo-unowned", Severity: finding.Warn, Message: "TODO left behind. Link an issue or do it."},

	"@typescript-eslint/no-explicit-any": {ID: "code/any-type", Severity: finding.Warn, Message: "any defeats the type checker. Name the type."},

	eslintUnusedDirective: {ID: "artifact/unused-suppression", Severity: finding.Info, Message: "eslint-disable for a rule that reports nothing here. Delete it."},

	"sonarjs/cognitive-complexity":         {ID: "shape/complex-function", Severity: finding.Warn, Message: "Function is too hard to hold in your head. Split it."},
	"sonarjs/no-identical-functions":       {ID: "shape/duplicate-block", Severity: finding.Warn, Message: "This function already exists elsewhere. Call it."},
	"sonarjs/no-duplicated-branches":       {ID: "shape/duplicate-block", Severity: finding.Warn, Message: "Two branches with the same body. Combine them."},
	"sonarjs/no-redundant-boolean":         {ID: "structure/redundant-boolean", Severity: finding.Warn, Message: "Comparing to a boolean. Use the expression itself."},
	"sonarjs/no-collapsible-if":            {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "Two nested ifs. Combine the conditions."},
	"sonarjs/no-redundant-jump":            {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "Jump that changes nothing. Delete it."},
	"sonarjs/no-small-switch":              {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "Switch with one case. Use an if."},
	"sonarjs/prefer-immediate-return":      {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "Assigned only to be returned. Return the expression."},
	"sonarjs/prefer-single-boolean-return": {ID: "structure/if-else-returns-boolean", Severity: finding.Warn, Message: "Branching to return a boolean. Return the condition."},
	"sonarjs/no-inverted-boolean-check":    {ID: "structure/redundant-boolean", Severity: finding.Info, Message: "Negated comparison. Invert the operator."},
	"sonarjs/no-identical-conditions":      {ID: "structure/duplicate-condition", Severity: finding.Error, Message: "The same condition tested twice. One branch is dead."},
	"sonarjs/no-all-duplicated-branches":   {ID: "structure/duplicate-condition", Severity: finding.Error, Message: "Every branch does the same thing. The condition does nothing."},

	"unicorn/no-abusive-eslint-disable": {ID: "artifact/blanket-suppression", Severity: finding.Warn, Message: "eslint-disable that names no rule silences all of them. Name the one it is for."},

	"unicorn/no-useless-undefined": {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "Explicit undefined that changes nothing. Delete it."},
	"unicorn/no-lonely-if":         {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "Two nested ifs. Combine the conditions."},
}

// eslintEmptyCatch is the key an empty block is looked up under when it is the
// body of a catch. no-empty says "Empty block statement." about that and about
// an empty if alike; the config has no-restricted-syntax mark the catches, and
// a no-empty report at a marked position is the one that threw an error away.
const eslintEmptyCatch = "no-empty/catch"

// eslintUnusedDirective is the key eslint's report of a disable comment that
// disabled nothing is looked up under. Eslint gives it no rule id.
const eslintUnusedDirective = "unused-disable-directive"

// eslintLimits are the rules whose answer depends on a number SlopCop sets. A
// disable comment for one of them may be earning its keep at the repository's
// own limit while looking unused at this one.
var eslintLimits = map[string]bool{
	"complexity": true, "max-depth": true, "max-params": true,
	"max-lines-per-function": true, "max-nested-callbacks": true,
	"sonarjs/cognitive-complexity": true,
}

var eslintUnusedRe = regexp.MustCompile(`^Unused eslint-disable directive \(no problems were reported from (.+)\)\.$`)

// eslintDirectiveIsStale decides whether a report of an unused disable comment
// can be trusted. The config SlopCop lints with enables a fraction of what the
// repository's does, so the comment counts as unused only when every rule it
// names is one SlopCop asked about, and none of them turns on a limit.
func eslintDirectiveIsStale(message string) bool {
	m := eslintUnusedRe.FindStringSubmatch(message)
	if m == nil {
		return false
	}
	for _, rule := range strings.Split(m[1], " or ") {
		rule = strings.Trim(rule, "'")
		if _, asked := eslintInterest[rule]; !asked || eslintLimits[rule] {
			return false
		}
	}
	return true
}

type eslintFile struct {
	FilePath string `json:"filePath"`
	Messages []struct {
		RuleID   string `json:"ruleId"`
		Severity int    `json:"severity"`
		Message  string `json:"message"`
		Line     int    `json:"line"`
		Column   int    `json:"column"`
		// Fatal marks a file eslint could not parse, and so did not lint.
		Fatal bool `json:"fatal"`
	} `json:"messages"`
}

func (e *ESLint) Execute(ctx context.Context, r Run) ([]finding.Finding, error) {
	args := []string{"--format", "json", "--no-error-on-unmatched-pattern"}

	if e.ownConfig {
		args = append(args, "--config", e.configPath, "--no-config-lookup")
	} else if e.configPath == "" && !hasAnyConfig(r.Root) {
		// Nothing to lint with. Ready() should have caught this; being wrong
		// here would mean eslint linting with its built-in defaults, which are
		// not the questions SlopCop asked.
		return nil, nil
	}

	args = append(args, r.Paths...)

	// eslint exits 1 when any rule set to "error" fires, which is a finding and
	// not a failure. 2 is the status it keeps for not having linted at all.
	out, err := invoke(ctx, invocation{Dir: r.Root, Bin: r.Bin, Args: args, FindingsExit: 1})
	if err != nil {
		return nil, err
	}

	var files []eslintFile
	if err := decodeFirstJSON(out, &files); err != nil {
		return nil, err
	}

	var found []finding.Finding
	var unread Unread
	for _, file := range files {
		path := relative(r.Root, file.FilePath)
		catches := map[[2]int]bool{}
		for _, m := range file.Messages {
			if m.RuleID == "no-restricted-syntax" {
				catches[[2]int{m.Line, m.Column}] = true
			}
		}
		for _, m := range file.Messages {
			if m.Fatal {
				unread.add(path, m.Message)
				continue
			}
			if m.RuleID == "" && eslintDirectiveIsStale(m.Message) {
				m.RuleID = eslintUnusedDirective
			}
			if m.RuleID == "no-empty" && catches[[2]int{m.Line, m.Column}] {
				m.RuleID = eslintEmptyCatch
			}
			if m.RuleID == "" {
				continue // a parse error, not a finding
			}
			f, ok := emit(eslintInterest, r.Cfg, e.Name(), m.RuleID,
				path, m.Line, m.Column, m.Message, "")
			if ok {
				found = append(found, f)
			}
		}
	}
	return found, unread.orNil()
}

func hasAnyConfig(root string) bool {
	for _, name := range eslintConfigNames {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			return true
		}
	}
	return false
}

// ShippedESLintConfig is the config the toolchain should install, exposed so
// `slopcop toolchain --write` can lay it down next to the plugins.
func ShippedESLintConfig() []byte { return eslintConfig }

// ESLintConfigName is where the toolchain is expected to put it.
const ESLintConfigName = "eslint.config.mjs"
