package adapters

import (
	"context"
	"regexp"
	"strings"

	"github.com/siddarthkay/slopcop/internal/finding"
)

// Ruff answers the Python structure questions from a real AST, and does it
// fast enough that running it on every push is not a decision anybody has to
// think about.
//
// It runs --isolated, so the repository's pyproject.toml cannot change what
// SlopCop asks. A repo that has turned ERA001 off for its own linting has not
// thereby decided that commented-out code is fine.
type Ruff struct{}

func (*Ruff) Name() string { return "ruff" }
func (*Ruff) Bin() string  { return "ruff" }

func (*Ruff) Owns(paths []string) []string { return filterExt(paths, "py", "pyi") }

func (*Ruff) Ready(string, []string) (bool, string) { return true, "" }

// ruffSelect is what SlopCop asks ruff to look for. Anything outside this list
// is a repository's own business.
var ruffSelect = strings.Join([]string{
	"ERA",   // commented-out code
	"T20",   // print and pprint left in
	"C901",  // too complex
	"PLR09", // too many arguments, branches, statements, returns
	"SIM",   // code that is not in its simplest form
	"RET",   // return-flow slop, including else-after-return
	"TRY",   // error handling theatre
	"BLE",   // blind except
	"E722",  // bare except
	"TD",    // TODO hygiene
	"FIX",   // FIXME and friends left behind
	"ANN401",
	"ARG",    // parameters nothing uses
	"PIE",    // unnecessary code
	"S110",   // try/except/pass
	"PGH004", // a noqa that names no rule
	"RUF100", // a noqa for a rule that does not fire there
}, ",")

// ruffThresholds are the limits the Go and JavaScript configurations use.
// --isolated leaves ruff on its own defaults, and its default complexity limit
// is half of theirs, so without these Python is held to a stricter standard
// than the file next to it.
var ruffThresholds = []string{
	"lint.mccabe.max-complexity = 20", // gocyclo min-complexity, eslint complexity
	"lint.pylint.max-statements = 50", // funlen statements
	// revive argument-limit, and the native rule's "more than 6"
	"lint.pylint.max-args = 6",
	"lint.pylint.max-positional-args = 6",
}

var ruffInterest = Interest{
	"ERA001":  {ID: "comment/commented-out-code", Severity: finding.Warn, Message: "Commented-out code. Git remembers it. Delete it."},
	"T201":    {ID: "code/debug-logging", Severity: finding.Warn, Message: "print left in. Remove it or use the logger."},
	"T203":    {ID: "code/debug-logging", Severity: finding.Warn, Message: "pprint left in. Remove it or use the logger."},
	"C901":    {ID: "shape/complex-function", Severity: finding.Warn, Message: "Function is too hard to hold in your head. Split it."},
	"PLR0911": {ID: "shape/complex-function", Severity: finding.Warn, Message: "Too many return points. Split the function."},
	"PLR0912": {ID: "shape/complex-function", Severity: finding.Warn, Message: "Too many branches. Split the function."},
	"PLR0913": {ID: "structure/too-many-params", Severity: finding.Warn, Message: "Too many parameters. Pass one object, or split the function."},
	"PLR0917": {ID: "structure/too-many-params", Severity: finding.Warn, Message: "Too many positional parameters. Pass one object, or split the function."},
	"PLR0915": {ID: "shape/long-function", Severity: finding.Warn, Message: "Too many statements in one function. Split it."},
	"RET501":  {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "return None where a bare return says the same."},
	"RET502":  {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "Bare return in a function that returns a value elsewhere. Write return None."},
	"RET503":  {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "Returns a value on some paths and falls off the end on others. Write the return."},
	"RET504":  {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "Assigned only to be returned. Return the expression."},
	"RET505":  {ID: "structure/else-after-return", Severity: finding.Warn, Message: "else after return. Drop the else and unindent the body."},
	"RET506":  {ID: "structure/else-after-return", Severity: finding.Warn, Message: "else after raise. Drop the else and unindent the body."},
	"RET507":  {ID: "structure/else-after-return", Severity: finding.Warn, Message: "else after continue. Drop the else and unindent the body."},
	"RET508":  {ID: "structure/else-after-return", Severity: finding.Warn, Message: "else after break. Drop the else and unindent the body."},
	"SIM102":  {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "Two nested ifs. Combine the conditions."},
	"SIM103":  {ID: "structure/if-else-returns-boolean", Severity: finding.Warn, Message: "Branching to return a boolean. Return the condition."},
	"SIM105":  {ID: "code/empty-catch", Severity: finding.Warn, Message: "try/except/pass. Use contextlib.suppress, and say what you are suppressing."},
	"SIM108":  {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "if/else assigning one variable. Use a conditional expression."},
	"SIM110":  {ID: "structure/loop-to-build-array", Severity: finding.Warn, Message: "Loop that only builds a boolean. Use any() or all()."},
	"SIM114":  {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "Two branches with the same body. Combine them with or."},
	"SIM118":  {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "Iterating .keys(). Iterate the mapping."},
	"SIM210":  {ID: "structure/redundant-boolean", Severity: finding.Warn, Message: "Ternary that returns a boolean. Use the condition."},
	"SIM211":  {ID: "structure/redundant-boolean", Severity: finding.Warn, Message: "Ternary that returns a boolean. Negate the condition."},
	"SIM212":  {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "Ternary on a negated condition. Swap the arms."},
	"SIM220":  {ID: "structure/duplicate-condition", Severity: finding.Error, Message: "A condition and its own negation. This is always false."},
	"SIM221":  {ID: "structure/duplicate-condition", Severity: finding.Error, Message: "A condition or its own negation. This is always true."},
	"SIM222":  {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "or True makes the whole condition true. The rest of it is dead."},
	"SIM223":  {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "and False makes the whole condition false. The rest of it is dead."},
	"TRY002":  {ID: "code/stringly-typed-error", Severity: finding.Info, Message: "Raising a bare Exception. Define an error type."},
	"TRY201":  {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "raise naming the exception just caught. A bare raise does the same."},
	"TRY300":  {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "return inside try where else would do."},
	"TRY301":  {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "raise inside try, caught by its own except. Split them."},
	"TRY203":  {ID: "code/pointless-rethrow", Severity: finding.Warn, Message: "try/except that only re-raises. Delete it."},
	"TRY401":  {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "logging.exception already records the exception. Leave it out of the message."},
	"TRY400":  {ID: "code/log-and-swallow", Severity: finding.Warn, Message: "logging.error in an except block. Use logging.exception or re-raise."},
	"BLE001":  {ID: "code/broad-except", Severity: finding.Warn, Message: "Catching everything hides the bug you have not met yet."},
	"E722":    {ID: "code/broad-except", Severity: finding.Warn, Message: "Bare except. Name the exception you expect."},
	"S110":    {ID: "code/empty-catch", Severity: finding.Error, Message: "Exception caught and ignored. Handle it or let it propagate."},
	"TD002":   {ID: "comment/todo-unowned", Severity: finding.Warn, Message: "TODO with no owner. Put a name on it."},
	"TD003":   {ID: "comment/todo-unowned", Severity: finding.Warn, Message: "TODO with no issue link. Link one or do it."},
	"FIX001":  {ID: "artifact/todo-stub", Severity: finding.Warn, Message: "FIXME left behind."},
	"FIX002":  {ID: "comment/todo-unowned", Severity: finding.Warn, Message: "TODO left behind."},
	"FIX003":  {ID: "artifact/todo-stub", Severity: finding.Warn, Message: "XXX left behind."},
	"FIX004":  {ID: "artifact/todo-stub", Severity: finding.Warn, Message: "HACK left behind."},
	"ANN401":  {ID: "code/any-type", Severity: finding.Warn, Message: "Any defeats the type checker. Name the type."},
	"ARG001":  {ID: "structure/dead-parameter", Severity: finding.Info, Message: "Parameter nothing reads. Delete it."},
	"ARG002":  {ID: "structure/dead-parameter", Severity: finding.Info, Message: "Parameter nothing reads. Delete it."},
	"ARG003":  {ID: "structure/dead-parameter", Severity: finding.Info, Message: "Parameter nothing reads. Delete it."},
	"ARG004":  {ID: "structure/dead-parameter", Severity: finding.Info, Message: "Parameter nothing reads. Delete it."},
	"ARG005":  {ID: "structure/dead-parameter", Severity: finding.Info, Message: "Lambda parameter nothing reads. Delete it."},
	"PIE790":  {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "Unnecessary pass. Delete it."},
	"PIE794":  {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "Field defined twice in one class."},
	"PGH004":  {ID: "artifact/blanket-suppression", Severity: finding.Warn, Message: "noqa that names no rule silences all of them. Name the one it is for."},
	"RUF100":  {ID: "artifact/unused-suppression", Severity: finding.Info, Message: "noqa for a rule that reports nothing here. Delete it."},
}

// ruffLimits are the rules whose answer depends on a number SlopCop sets. A
// noqa for one of them may be earning its keep at the repository's own limit
// while looking unused at this one.
var ruffLimits = map[string]bool{
	"C901": true, "PLR0911": true, "PLR0912": true, "PLR0913": true, "PLR0915": true, "PLR0917": true,
}

var ruffUnusedCodes = regexp.MustCompile("\\bunused: ([^;)]*)")

// ruffNoqaIsStale decides whether an unused-noqa report can be trusted. Ruff
// was asked about a fraction of the rules the repository lints with, so a
// directive counts as unused only when every code it names is one ruff was
// asked about here, and none of them turns on a limit.
func ruffNoqaIsStale(message string) bool {
	if strings.Contains(message, "non-enabled:") || strings.Contains(message, "unknown:") {
		return false
	}
	m := ruffUnusedCodes.FindStringSubmatch(message)
	if m == nil {
		return false
	}
	for _, code := range strings.Split(m[1], ",") {
		code = strings.Trim(code, " `")
		if _, asked := ruffInterest[code]; !asked || ruffLimits[code] {
			return false
		}
	}
	return true
}

type ruffDiagnostic struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Filename string `json:"filename"`
	Location struct {
		Row    int `json:"row"`
		Column int `json:"column"`
	} `json:"location"`
}

func (u *Ruff) Execute(ctx context.Context, r Run) ([]finding.Finding, error) {
	args := []string{
		"check",
		"--isolated",  // the repository's own config must not change the verdict
		"--no-cache",  // ruff is fast enough, and a stale cache is worse than a rerun
		"--exit-zero", // findings are the output, not the exit status
		"--output-format", "json",
		"--select", ruffSelect,
	}
	for _, threshold := range ruffThresholds {
		args = append(args, "--config", threshold)
	}
	args = append(args, "--")
	args = append(args, r.Paths...)

	// With --exit-zero the only status left is the one for a run that did not
	// finish: a selector this version does not know, or a crash.
	out, err := invoke(ctx, invocation{Dir: r.Root, Bin: r.Bin, Args: args})
	if err != nil {
		return nil, err
	}

	var diags []ruffDiagnostic
	if err := decodeFirstJSON(out, &diags); err != nil {
		return nil, err
	}

	var found []finding.Finding
	var unread Unread
	for _, d := range diags {
		path := relative(r.Root, d.Filename)
		if ruffSyntaxError(d.Code) {
			unread.add(path, d.Message)
			continue
		}
		if d.Code == "RUF100" && !ruffNoqaIsStale(d.Message) {
			continue
		}
		f, ok := emit(ruffInterest, r.Cfg, u.Name(), d.Code,
			path, d.Location.Row, d.Location.Column, d.Message, "")
		if ok {
			found = append(found, f)
		}
	}
	return found, unread.orNil()
}

// ruffSyntaxError recognises a file ruff could not parse. It is reported as a
// diagnostic among the findings, under a code that has changed twice: E999,
// then none at all, then invalid-syntax.
func ruffSyntaxError(code string) bool {
	return code == "" || code == "invalid-syntax" || code == "E999"
}
