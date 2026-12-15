package rules

import (
	"bytes"
	"regexp"

	"github.com/siddarthkay/slopcop/internal/finding"
	"github.com/siddarthkay/slopcop/internal/lang"
)

// Structure rules are the fallback for "is this the simplest form of itself".
//
// Every one of them is done better by a real parser, so each declares the
// adapters that supersede it: when golangci-lint has already read the Go file
// with a type checker, or ruff has read the Python with an AST, the native
// guess is skipped for that file and the adapter's answer stands. What is left
// is the languages nobody ships a good linter for, where a careful regex over
// a line and its two neighbours is better than nothing.
var structureRules = []*Rule{
	{
		ID:           "structure/too-many-params",
		Severity:     finding.Warn,
		Target:       Code,
		Message:      "More than 6 parameters. Pass one struct, or split the function.",
		Kinds:        []lang.Kind{lang.KindCode},
		SupersededBy: []string{"golangci-lint", "ruff", "eslint", "clippy"},
		Lits:         []string{"function", "func ", "fn ", "def ", "public", "private", "protected", "=>"},
		Fn: func(c *Ctx) bool {
			if !funcStartRe.Match(c.Text) {
				return false
			}
			m := parenRe.FindSubmatch(c.Text)
			if m == nil || len(bytes.TrimSpace(m[1])) == 0 {
				return false
			}
			return len(splitTopLevel(m[1])) > maxParams
		},
		FixtureExt: "js",
		Hits:       []string{"function build(a, b, c, d, e, f, g) {"},
		Misses:     []string{"function build(a, b, c, d, e, f) {"},
	},
	{
		ID:           "structure/else-after-return",
		Severity:     finding.Warn,
		Target:       Code,
		Message:      "else after return. Drop the else and unindent the body.",
		Kinds:        []lang.Kind{lang.KindCode},
		SupersededBy: []string{"golangci-lint", "ruff", "eslint", "clippy"},
		Lits:         []string{"else"},
		Fn: func(c *Ctx) bool {
			if !elseRe.Match(c.Text) {
				return false
			}
			return terminatorRe.Match(bytes.TrimSpace(c.CodeAt(-1)))
		},
		FixtureExt:  "js",
		FixtureLine: 1,
		Hits:        []string{"  return a\n} else {"},
		Misses:      []string{"  a++\n} else {"},
	},
	{
		ID:           "structure/redundant-boolean",
		Severity:     finding.Warn,
		Target:       Code,
		Message:      "Comparing to a boolean. Use the expression itself.",
		Kinds:        []lang.Kind{lang.KindCode},
		SupersededBy: []string{"golangci-lint", "eslint", "clippy"},
		Lits:         []string{"true", "false"},
		Pattern:      `(?:[!=]==?\s*(?:true|false)\b|\?\s*true\s*:\s*false|\?\s*false\s*:\s*true|\breturn\s+(?:true|false)\s*\?)`,
		Hits:         []string{"if (ok == true) {", "return x ? true : false"},
		Misses:       []string{"if (ok) {", "return true"},
	},
	{
		ID:           "structure/if-else-returns-boolean",
		Severity:     finding.Warn,
		Target:       Code,
		Message:      "Branching to return a boolean. Return the condition.",
		Kinds:        []lang.Kind{lang.KindCode},
		SupersededBy: []string{"golangci-lint", "eslint", "clippy", "ruff"},
		Lits:         []string{"if"},
		Fn: func(c *Ctx) bool {
			if !ifOpenRe.Match(c.Text) {
				return false
			}
			if !returnBoolRe.Match(bytes.TrimSpace(c.CodeAt(1))) {
				return false
			}
			after := bytes.TrimSpace(c.CodeAt(2))
			return elseRe.Match(after) || returnBoolRe.Match(after)
		},
		FixtureExt: "js",
		Hits:       []string{"if (a > b) {\n  return true\n} else {"},
	},
	{
		ID:           "structure/passthrough-wrapper",
		Severity:     finding.Warn,
		Target:       Code,
		Message:      "Wrapper that only forwards its arguments. Call the inner function.",
		Kinds:        []lang.Kind{lang.KindCode},
		SupersededBy: []string{"eslint"},
		Lits:         []string{"function", "func ", "fn ", "def ", "=>"},
		Fn: func(c *Ctx) bool {
			def := funcNameRe.FindSubmatch(c.Text)
			if def == nil {
				return false
			}
			name := firstNonEmpty(def[1:])
			fwd := forwardRe.FindSubmatch(bytes.TrimSpace(c.CodeAt(1)))
			if fwd == nil || !closeBrace.Match(bytes.TrimSpace(c.CodeAt(2))) {
				return false
			}
			params := parenRe.FindSubmatch(c.Text)
			if params == nil {
				return false
			}
			return normaliseParams(params[1]) == normaliseParams(fwd[2]) && string(fwd[1]) != name
		},
		FixtureExt: "js",
		Hits:       []string{"function save(a, b) {\n  return store(a, b);\n}"},
		Misses:     []string{"function save(a, b) {\n  return store(b, a);\n}"},
	},
	{
		ID:           "structure/trivial-accessor",
		Severity:     finding.Warn,
		Target:       Code,
		Message:      "Accessor that only touches the field. Use the field.",
		Kinds:        []lang.Kind{lang.KindCode},
		SupersededBy: []string{"eslint"},
		Lits:         []string{"get ", "set ", "public", "private", "protected", "def "},
		Fn: func(c *Ctx) bool {
			if !accessorRe.Match(c.Text) {
				return false
			}
			if !closeBrace.Match(bytes.TrimSpace(c.CodeAt(2))) {
				return false
			}
			body := bytes.TrimSpace(c.CodeAt(1))
			return trivialGet.Match(body) || trivialSet.Match(body)
		},
		FixtureExt: "ts",
		Hits:       []string{"  get name() {\n    return this.name;\n  }"},
	},
	{
		ID:           "structure/empty-constructor",
		Severity:     finding.Warn,
		Target:       Code,
		Message:      "Constructor that does nothing. Delete it.",
		Kinds:        []lang.Kind{lang.KindCode},
		SupersededBy: []string{"eslint"},
		Lits:         []string{"constructor"},
		Fn: func(c *Ctx) bool {
			if emptyCtorRe.Match(c.Text) {
				return true
			}
			opened := ctorOpenRe.FindSubmatch(c.Text)
			if opened == nil {
				return false
			}
			next := bytes.TrimSpace(c.CodeAt(1))
			if closeBrace.Match(next) {
				return true
			}
			super := superCallRe.FindSubmatch(next)
			return super != nil &&
				closeBrace.Match(bytes.TrimSpace(c.CodeAt(2))) &&
				normaliseParams(opened[1]) == normaliseParams(super[1])
		},
		FixtureExt: "ts",
		Hits:       []string{"  constructor() {}"},
	},
	{
		ID:       "structure/singleton",
		Severity: finding.Warn,
		Target:   Code,
		Message:  "Singleton ceremony. Export the value.",
		Kinds:    []lang.Kind{lang.KindCode},
		Lits:     []string{"getinstance", "get_instance", "sharedinstance", "static instance", "static readonly instance"},
		Pattern:  `\b(?:getInstance|get_instance|sharedInstance)\s*\(|static\s+(?:readonly\s+)?instance\b`,
		Hits:     []string{"public static getInstance() {"},
	},
	{
		ID:       "structure/interface-prefix",
		Severity: finding.Warn,
		Target:   Code,
		Message:  "Hungarian interface name. Drop the I.",
		Kinds:    []lang.Kind{lang.KindCode},
		Lits:     []string{"interface", "type"},
		Pattern:  `\b(?:interface|type)\s+I[A-Z]\w*`,
		Hits:     []string{"interface IUserService {"},
		Misses:   []string{"interface UserService {", "type Input struct{}"},
	},
	{
		ID:       "structure/promise-wrapper",
		Severity: finding.Warn,
		Target:   Code,
		Message:  "new Promise around something that is already a promise. Return it.",
		Langs:    []string{"javascript", "typescript"},
		Lits:     []string{"new promise"},
		Fn: func(c *Ctx) bool {
			if !bytes.Contains(bytes.ToLower(c.Text), []byte("new promise")) {
				return false
			}
			body := append(append([]byte{}, c.CodeAt(1)...), c.CodeAt(2)...)
			return bytes.Contains(body, []byte(".then("))
		},
		FixtureExt: "js",
		Hits:       []string{"return new Promise((res, rej) => {\n  fetch(url).then(res)\n})"},
	},
	{
		ID:       "structure/loop-to-build-array",
		Severity: finding.Warn,
		Target:   Code,
		Message:  "Loop that only appends. Use map or filter.",
		// Go, Rust and C have no map or filter to reach for, so appending in a
		// loop is the idiom there rather than a smell.
		Langs:        []string{"javascript", "typescript", "python", "ruby", "php", "kotlin", "swift"},
		SupersededBy: []string{"ruff", "eslint"},
		Lits:         []string{"for"},
		Fn: func(c *Ctx) bool {
			if !forOpenRe.Match(c.Text) {
				return false
			}
			if !appendRe.Match(bytes.TrimSpace(c.CodeAt(1))) {
				return false
			}
			return closeBrace.Match(bytes.TrimSpace(c.CodeAt(2)))
		},
		FixtureExt: "js",
		Hits:       []string{"for (const x of xs) {\n  out.push(f(x));\n}"},
	},
}

// maxParams matches revive's argument-limit, so the native fallback and the
// adapter agree about where too many becomes too many.
const maxParams = 6

var (
	funcStartRe = regexp.MustCompile(
		`(?:^|\s)(?:function\b|func\b|fn\b|def\b|sub\b|=>\s*\{|\b(?:public|private|protected|static|async|override)\s+[\w<>\[\]*&,. ]+\s+\w+\s*\()`)
	parenRe   = regexp.MustCompile(`\(([^)]*)\)`)
	elseRe    = regexp.MustCompile(`^\s*\}?\s*(?:else\b|elif\b)`)
	ifOpenRe  = regexp.MustCompile(`^\s*if[\s(].*\)?\s*[{:]?\s*$`)
	forOpenRe = regexp.MustCompile(`^\s*for[\s(]`)
	appendRe  = regexp.MustCompile(
		`^[\w.$\[\]]+\s*(?:\.push\(|\.append\(|\.add\(|=\s*append\()`)
	terminatorRe = regexp.MustCompile(`^(?:return|throw|raise|continue|break|panic|os\.Exit|process\.exit)\b`)
	returnBoolRe = regexp.MustCompile(`^return\s+(?:true|false|True|False)\s*;?$`)
	funcNameRe   = regexp.MustCompile(
		`(?:function\s+(\w+)|(?:const|let|var)\s+(\w+)\s*=.*=>|\bfunc\s+(\w+)\s*\(|\bdef\s+(\w+)\s*\()`)
	forwardRe   = regexp.MustCompile(`^return\s+([\w.]+)\s*\(([^)]*)\)\s*;?$`)
	accessorRe  = regexp.MustCompile(`^\s*(?:public\s+|private\s+|protected\s+)?(?:get\s+|set\s+)?\w+\s*\([^)]*\)\s*(?::\s*[\w<>\[\]|]+\s*)?\{\s*$`)
	trivialGet  = regexp.MustCompile(`^return\s+(?:this|self)\.[\w$]+\s*;?$`)
	trivialSet  = regexp.MustCompile(`^(?:this|self)\.[\w$]+\s*=\s*[\w$]+\s*;?$`)
	emptyCtorRe = regexp.MustCompile(`constructor\s*\(\s*\)\s*\{\s*\}`)
	ctorOpenRe  = regexp.MustCompile(`constructor\s*\(([^)]*)\)\s*\{\s*$`)
	superCallRe = regexp.MustCompile(`^super\s*\(([^)]*)\)\s*;?$`)
)

func firstNonEmpty(groups [][]byte) string {
	for _, g := range groups {
		if len(g) > 0 {
			return string(g)
		}
	}
	return ""
}

// splitTopLevel splits on commas that are not inside brackets, so a generic
// type argument or a default value does not read as an extra parameter.
func splitTopLevel(text []byte) [][]byte {
	var parts [][]byte
	depth := 0
	start := 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '(', '[', '{', '<':
			depth++
		case ')', ']', '}', '>':
			depth--
		case ',':
			if depth == 0 {
				if p := bytes.TrimSpace(text[start:i]); len(p) > 0 {
					parts = append(parts, p)
				}
				start = i + 1
			}
		}
	}
	if p := bytes.TrimSpace(text[start:]); len(p) > 0 {
		parts = append(parts, p)
	}
	return parts
}

// normaliseParams reduces a parameter list to its names, so `a: string` and `a`
// compare equal when checking whether a wrapper forwards unchanged.
func normaliseParams(text []byte) string {
	var out []byte
	for i, p := range splitTopLevel(text) {
		if j := bytes.IndexAny(p, ":="); j >= 0 {
			p = bytes.TrimSpace(p[:j])
		}
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, p...)
	}
	return string(out)
}
