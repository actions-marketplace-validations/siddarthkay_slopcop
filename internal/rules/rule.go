// Package rules holds SlopCop's native rules and the machinery that runs them.
//
// A rule is data: an id, a severity, a sentence for the author, and either a
// regular expression or a predicate over a line and its neighbours. Rules that
// need a whole file are separate, because a rule that reads structure must
// refuse to answer when it has only been shown a diff hunk.
//
// Every rule carries its own fixtures. The test suite runs them, which keeps a
// rule and its examples from drifting apart and lets `slopcop explain` print a
// worked case for any rule id.
package rules

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/siddarthkay/slopcop/internal/finding"
	"github.com/siddarthkay/slopcop/internal/lang"
	"github.com/siddarthkay/slopcop/internal/prefilter"
	"github.com/siddarthkay/slopcop/internal/source"
)

// Target is the half of a line a rule judges.
type Target uint8

const (
	// Comment is the comment body of a source line. Markdown body text is not
	// a comment, so prose-of-code rules do not fire on documentation.
	Comment Target = iota
	// Prose is human language wherever it appears: source comments, markdown,
	// PR bodies, commit messages.
	Prose
	// Code is the code half of a line, with any trailing comment removed.
	Code
	// Raw is the untouched line. Used only where the distinction is the point,
	// as with an AI attribution that could be in either half.
	Raw
)

// Ctx is what a predicate rule gets to look at.
type Ctx struct {
	File *source.File
	Idx  int
	Text []byte

	words []string
	scr   []byte
}

// Line is the line under test.
func (c *Ctx) Line() source.Line { return c.File.Lines[c.Idx] }

// Rel returns the line n positions away, but only when it is genuinely
// adjacent in the file. In a diff hunk the next entry in the slice can be fifty
// lines further down, and a rule that assumed otherwise would be reading a line
// that never sat next to this one.
func (c *Ctx) Rel(n int) (source.Line, bool) {
	i := c.Idx + n
	if i < 0 || i >= len(c.File.Lines) {
		return source.Line{}, false
	}
	got := c.File.Lines[i]
	if got.Num != c.Line().Num+n {
		return source.Line{}, false
	}
	return got, true
}

// CodeAt returns the code half of the line n positions away, empty when absent.
func (c *Ctx) CodeAt(n int) []byte {
	l, ok := c.Rel(n)
	if !ok {
		return nil
	}
	return l.Code
}

// RawAt returns the raw line n positions away, empty when absent.
func (c *Ctx) RawAt(n int) []byte {
	l, ok := c.Rel(n)
	if !ok {
		return nil
	}
	return l.Raw
}

// Words returns the identifier words on the next line's code, reusing a buffer
// so the hot path does not allocate.
func (c *Ctx) Words(code []byte) []string {
	c.words = source.IdentifierWords(code, c.words)
	return c.words
}

// Rule is one line-level check.
type Rule struct {
	ID       string
	Severity finding.Severity
	Message  string
	Target   Target

	// Pattern is a regular expression over the target text. Exactly one of
	// Pattern and Fn is set.
	Pattern string
	Fn      func(*Ctx) bool

	// Lits are lowercase literals, any one of which must appear in the line for
	// the rule to have a chance. They are the prefilter: a rule with literals
	// costs one automaton edge per byte instead of one regex run per line. A
	// rule with no literals runs on every line, so leave Lits empty only when
	// the check genuinely has no required substring.
	Lits []string

	// Kinds restricts the rule to certain language families. Empty means any.
	Kinds []lang.Kind
	// Langs restricts the rule to named languages. Empty means any.
	Langs []string
	// SkipLangs excludes named languages.
	SkipLangs []string

	// SupersededBy names the adapters that answer this question with a real
	// parser. When one of them has reported on a file, the native guess is
	// dropped for that file: two findings for one problem is noise, and the
	// parser is right more often than the regex.
	SupersededBy []string

	// FixtureExt is the extension the Hits and Misses are parsed as, so a
	// multi-line fixture exercises the same classification the real file would.
	FixtureExt string
	// FixtureLine is which line of a multi-line fixture is the one under test,
	// counted from zero. A rule that reads the line above itself needs this.
	FixtureLine int

	// Hits must all trigger the rule; Misses must not. Run as tests.
	Hits   []string
	Misses []string

	re  *regexp.Regexp
	idx int32
}

// FileRule reads a whole file and reports the line that shows the problem, or
// zero for no finding.
type FileRule struct {
	ID       string
	Severity finding.Severity
	Message  string
	Fn       func(*source.File) int
	// WholeOnly marks a rule that cannot answer honestly from a diff hunk.
	WholeOnly bool
	// SupersededBy names the adapters that measure this properly.
	SupersededBy []string
}

// PR is the metadata of a pull request, for the rules that judge one.
type PR struct {
	Title     string
	Body      string
	Additions int
	Files     int
	// MaxAdded comes from config so the size rule stays configurable.
	MaxAdded int
	MaxFiles int
}

// PRRule judges a pull request's title, body or size.
type PRRule struct {
	ID       string
	Severity finding.Severity
	Message  string
	Pattern  string
	Fn       func(*PR) bool

	Hits   []string
	Misses []string

	re *regexp.Regexp
}

// Registry is every native rule, compiled and prefiltered.
type Registry struct {
	Line []*Rule
	File []*FileRule
	// Change rules run on a diff only. A whole tree is not one change.
	Change []*ChangeRule
	PR     []*PRRule

	matcher *prefilter.Matcher
	always  []int32
	byID    map[string]any
}

var registry *Registry

// All returns the compiled registry, building it once.
func All() *Registry {
	if registry == nil {
		registry = build()
	}
	return registry
}

func build() *Registry {
	r := &Registry{byID: map[string]any{}}

	r.Line = append(r.Line, proseRules...)
	r.Line = append(r.Line, commentRules...)
	r.Line = append(r.Line, artifactRules...)
	r.Line = append(r.Line, codeRules...)
	r.Line = append(r.Line, structureRules...)
	r.File = append(r.File, densityRules...)
	r.File = append(r.File, shapeRules...)
	r.Change = append(r.Change, changeRules...)
	r.PR = append(r.PR, prRules...)

	b := prefilter.NewBuilder()
	for i, rule := range r.Line {
		rule.idx = int32(i)
		if rule.Pattern != "" {
			rule.re = regexp.MustCompile(rule.Pattern)
		}
		if len(rule.Lits) == 0 {
			r.always = append(r.always, rule.idx)
		}
		for _, lit := range rule.Lits {
			b.Add(strings.ToLower(lit), i)
		}
		r.byID[rule.ID] = rule
	}
	// The builder needs at least one literal per id slot; pad the id space so a
	// registry made entirely of predicate rules still builds.
	b.Add("\x00slopcop-sentinel", len(r.Line))
	r.matcher = b.Build()

	for _, rule := range r.File {
		r.byID[rule.ID] = rule
	}
	for _, rule := range r.Change {
		r.byID[rule.ID] = rule
	}
	for _, rule := range r.PR {
		if rule.Pattern != "" {
			rule.re = regexp.MustCompile(rule.Pattern)
		}
		r.byID[rule.ID] = rule
	}
	for i := range externalRules {
		if _, taken := r.byID[externalRules[i].ID]; !taken {
			r.byID[externalRules[i].ID] = &externalRules[i]
		}
	}
	return r
}

// Matcher is the prefilter automaton.
func (r *Registry) Matcher() *prefilter.Matcher { return r.matcher }

// Always is the set of line rules with no literal prefilter, which therefore
// run on every line.
func (r *Registry) Always() []int32 { return r.always }

// Rule looks up a line rule by index.
func (r *Registry) Rule(i int32) *Rule {
	if int(i) >= len(r.Line) {
		return nil
	}
	return r.Line[i]
}

// SupersededBy names the adapters that answer a rule id with a real parser.
// The engine drops a native finding when one of them reported on the same file.
func (r *Registry) SupersededBy(id string) []string {
	switch rule := r.byID[id].(type) {
	case *Rule:
		return rule.SupersededBy
	case *FileRule:
		return rule.SupersededBy
	default:
		return nil
	}
}

// Has reports whether an id names a real rule, so a typo in `disable` can be
// rejected instead of silently doing nothing.
func (r *Registry) Has(id string) bool {
	_, ok := r.byID[id]
	return ok
}

// IDs returns every native rule id, sorted.
func (r *Registry) IDs() []string {
	ids := make([]string, 0, len(r.byID))
	for id := range r.byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Doc is a rule as shown by `slopcop rules`.
type Doc struct {
	ID       string           `json:"id"`
	Severity finding.Severity `json:"severity"`
	Message  string           `json:"message"`
	Scope    string           `json:"scope"`
	Hits     []string         `json:"examples,omitempty"`
}

// Docs describes every native rule.
func (r *Registry) Docs() []Doc {
	docs := make([]Doc, 0, len(r.byID))
	for _, rule := range r.Line {
		docs = append(docs, Doc{rule.ID, rule.Severity, rule.Message, "line", rule.Hits})
	}
	for _, rule := range r.File {
		docs = append(docs, Doc{rule.ID, rule.Severity, rule.Message, "file", nil})
	}
	for _, rule := range r.Change {
		docs = append(docs, Doc{rule.ID, rule.Severity, rule.Message, "change", nil})
	}
	for _, rule := range r.PR {
		docs = append(docs, Doc{rule.ID, rule.Severity, rule.Message, "pull-request", rule.Hits})
	}
	for _, rule := range externalRules {
		docs = append(docs, Doc{rule.ID, rule.Severity, rule.Message, "external: " + strings.Join(rule.Sources, ", "), nil})
	}
	sort.Slice(docs, func(i, j int) bool { return docs[i].ID < docs[j].ID })
	return docs
}

// Applies reports whether a rule should run against this file at all.
func (rule *Rule) Applies(l lang.Lang) bool {
	if len(rule.Kinds) > 0 && !containsKind(rule.Kinds, l.Kind) {
		return false
	}
	if len(rule.Langs) > 0 && !containsString(rule.Langs, l.Name) {
		return false
	}
	if containsString(rule.SkipLangs, l.Name) {
		return false
	}
	return true
}

// TextFor picks the half of the line this rule reads. An empty result means the
// rule has nothing to look at and is skipped.
func (rule *Rule) TextFor(l source.Line) []byte {
	switch rule.Target {
	case Comment:
		// A markdown paragraph is documentation, not a code comment. Rules
		// about comments restating code must not fire on prose.
		if l.Kind == source.KindProse || !l.IsComment() {
			return nil
		}
		return l.Comment
	case Prose:
		if l.Kind == source.KindFenced {
			return nil
		}
		return l.Comment
	case Code:
		if l.Kind == source.KindFenced {
			return nil
		}
		return l.Code
	default:
		if l.Kind == source.KindFenced {
			return nil
		}
		return l.Raw
	}
}

// Test runs the rule against a fixture, classified the same way a real file
// would be, and reports on its first line. Fixtures may span lines, which is
// how the rules that read a neighbour are exercised.
func (rule *Rule) Test(text string) bool {
	ext := rule.FixtureExt
	if ext == "" {
		ext = "txt"
	}
	f := source.Parse("fixture."+ext, []byte(text))
	if rule.FixtureLine >= len(f.Lines) {
		return false
	}
	c := &Ctx{File: f, Idx: rule.FixtureLine}
	c.Text = rule.TextFor(c.Line())
	if len(c.Text) == 0 {
		// A one-line prose fixture has no code half and no comment marker.
		// Fall back to the raw text so a regex rule is still exercised.
		c.Text = c.Line().Raw
	}
	if rule.re != nil {
		return rule.re.Match(c.Text)
	}
	return rule.Fn(c)
}

// Match applies a compiled rule to already-selected text.
func (rule *Rule) Match(c *Ctx) bool {
	if rule.re != nil {
		return rule.re.Match(c.Text)
	}
	return rule.Fn(c)
}

// Test runs a pull-request rule against a body, for fixtures.
func (rule *PRRule) Test(pr *PR) bool {
	if rule.re != nil {
		return rule.re.MatchString(pr.Title + "\n" + pr.Body)
	}
	return rule.Fn(pr)
}

// Match applies a pull-request rule.
func (rule *PRRule) Match(pr *PR) bool { return rule.Test(pr) }

func containsKind(list []lang.Kind, k lang.Kind) bool {
	for _, x := range list {
		if x == k {
			return true
		}
	}
	return false
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Verify checks that every rule's fixtures agree with the rule, and that no
// literal prefilter can hide a match from the regex behind it. It is called
// from the tests and from `slopcop doctor --self-check`.
func (r *Registry) Verify() []error {
	var errs []error
	set := r.matcher.NewSet()
	var scratch []byte

	for _, rule := range r.Line {
		for _, hit := range rule.Hits {
			if !rule.Test(hit) {
				errs = append(errs, fmt.Errorf("%s: expected to fire on %q", rule.ID, hit))
			}
			if len(rule.Lits) == 0 {
				continue
			}
			set.Reset()
			scratch = prefilter.ToLowerASCII(scratch, []byte(hit))
			r.matcher.Match(scratch, set)
			if !containsID(set.IDs, rule.idx) {
				errs = append(errs, fmt.Errorf(
					"%s: prefilter would hide %q; its literals %v are not all present",
					rule.ID, hit, rule.Lits))
			}
		}
		for _, miss := range rule.Misses {
			if rule.Test(miss) {
				errs = append(errs, fmt.Errorf("%s: expected NOT to fire on %q", rule.ID, miss))
			}
		}
		if rule.re == nil && rule.Fn == nil {
			errs = append(errs, fmt.Errorf("%s: has neither a pattern nor a predicate", rule.ID))
		}
		if !strings.Contains(rule.ID, "/") {
			errs = append(errs, fmt.Errorf("%s: id must be namespaced as scope/name", rule.ID))
		}
	}

	for _, rule := range r.PR {
		for _, hit := range rule.Hits {
			if !rule.Test(&PR{Body: hit, MaxAdded: 1000, MaxFiles: 100}) {
				errs = append(errs, fmt.Errorf("%s: expected to fire on %q", rule.ID, hit))
			}
		}
		for _, miss := range rule.Misses {
			if rule.Test(&PR{Body: miss, MaxAdded: 1000, MaxFiles: 100}) {
				errs = append(errs, fmt.Errorf("%s: expected NOT to fire on %q", rule.ID, miss))
			}
		}
	}

	seen := map[string]bool{}
	for _, id := range r.IDs() {
		if seen[id] {
			errs = append(errs, fmt.Errorf("%s: duplicate rule id", id))
		}
		seen[id] = true
	}
	return errs
}

func containsID(ids []int32, want int32) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

// trimmed is a small helper the predicate rules lean on.
func trimmed(b []byte) []byte { return bytes.TrimSpace(b) }
