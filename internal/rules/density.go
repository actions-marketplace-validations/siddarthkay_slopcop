package rules

import (
	"bytes"
	"regexp"
	"strings"
	"sync"

	"github.com/siddarthkay/slopcop/internal/finding"
	"github.com/siddarthkay/slopcop/internal/lang"
	"github.com/siddarthkay/slopcop/internal/source"
)

// Density rules exist because some slop is a rate rather than a line. One em
// dash reads fine and forty is a tell; one bold phrase is emphasis and twelve
// is a machine hedging about which part mattered. A per-line rule cannot see
// either, so these read the whole file and report at the first line that shows
// the problem.
var densityRules = []*FileRule{
	{
		ID: "density/em-dash",
		// Informational for the same reason as prose/em-dash-pileup.
		Severity: finding.Info,
		Message:  "Em dash on nearly every line. Rewrite with full stops.",
		Fn: func(f *source.File) int {
			text, words := proseOf(f)
			if words < 80 {
				return 0
			}
			dashes := CountEmDashes(text)
			if dashes < 4 || per100(dashes, words) < 1.2 {
				return 0
			}
			return anchor(f, func(l source.Line) bool { return bytes.Contains(l.Raw, []byte("—")) })
		},
	},
	{
		ID:       "density/prose-tells",
		Severity: finding.Warn,
		Message:  "Marketing vocabulary and essay constructions keep recurring. Rewrite it plainly.",
		Fn:       proseTells,
	},
	{
		ID:       "density/bold-scatter",
		Severity: finding.Warn,
		Message:  "Bold scattered through the prose. Emphasise nothing, or one thing.",
		Fn: func(f *source.File) int {
			if f.Lang.Kind != lang.KindProse {
				return 0
			}
			text, words := proseOf(f)
			if words < 120 {
				return 0
			}
			bold := len(boldRe.FindAll(text, -1))
			if bold < 8 || per100(bold, words) < 2 {
				return 0
			}
			return anchor(f, func(l source.Line) bool { return boldRe.Match(l.Raw) })
		},
	},
	{
		ID:       "density/bullet-heavy",
		Severity: finding.Warn,
		Message:  "Almost every line is a bullet. Write the paragraph.",
		Fn: func(f *source.File) int {
			if f.Lang.Kind != lang.KindProse {
				return 0
			}
			var bullets, content int
			for _, l := range f.Lines {
				if l.Kind != source.KindProse {
					continue
				}
				content++
				if bulletRe.Match(l.Comment) {
					bullets++
				}
			}
			if content < 30 || bullets*100/content < 65 {
				return 0
			}
			return anchor(f, func(l source.Line) bool { return bulletRe.Match(l.Comment) })
		},
	},
	{
		ID:       "density/comment-bloat",
		Severity: finding.Warn,
		Message:  "More comment than code. Delete the commentary the code already states.",
		Fn: func(f *source.File) int {
			if f.Lang.Kind != lang.KindCode {
				return 0
			}
			comments, first := commentary(f)
			code := 0
			for _, l := range f.Lines {
				if l.Kind == source.KindTrailing && len(l.Comment) > 0 {
					comments++
				}
				if l.HasCode() {
					code++
				}
			}
			if comments+code < 25 || comments*100 <= 45*(comments+code) {
				return 0
			}
			return first
		},
	},
	{
		ID:       "density/commented-out-block",
		Severity: finding.Error,
		Message:  "Block of commented-out code. Delete it or make it real.",
		Fn:       commentedOutRun,
	},
	{
		ID:       "density/emoji-pileup",
		Severity: finding.Warn,
		Message:  "Emoji used as structure. Use headings and lists.",
		Fn: func(f *source.File) int {
			count := 0
			for _, l := range f.Lines {
				if l.Kind == source.KindFenced {
					continue
				}
				if HasEmoji(l.Raw) {
					count++
				}
			}
			if count < 6 {
				return 0
			}
			return anchor(f, func(l source.Line) bool { return HasEmoji(l.Raw) })
		},
	},
}

// Shape rules judge the size and layout of a file. Real linters measure these
// with a parser and a type checker, so each names the adapters that supersede
// it and the engine drops the native answer when one of them has run.
var shapeRules = []*FileRule{
	{
		ID:           "shape/long-function",
		Severity:     finding.Warn,
		Message:      "Function longer than 80 lines. Split it.",
		WholeOnly:    true,
		SupersededBy: []string{"golangci-lint", "ruff", "eslint", "clippy"},
		Fn: func(f *source.File) int {
			if f.Lang.Kind != lang.KindCode {
				return 0
			}
			line, length := longestFunction(f)
			if length <= maxFunctionLines {
				return 0
			}
			return line
		},
	},
	{
		ID:           "shape/deep-nesting",
		Severity:     finding.Warn,
		Message:      "Nested six levels deep. Return early or extract a function.",
		SupersededBy: []string{"golangci-lint", "ruff", "eslint", "clippy"},
		Fn: func(f *source.File) int {
			if f.Lang.Kind != lang.KindCode {
				return 0
			}
			unit := f.IndentUnit()
			for _, l := range f.Lines {
				if l.HasCode() && l.Indent/unit >= maxDepth {
					return l.Num
				}
			}
			return 0
		},
	},
	{
		ID:           "shape/god-file",
		Severity:     finding.Warn,
		Message:      "Over 800 lines of code in one file. Split it.",
		WholeOnly:    true,
		SupersededBy: []string{"golangci-lint", "ruff", "eslint"},
		Fn: func(f *source.File) int {
			if f.Lang.Kind != lang.KindCode {
				return 0
			}
			code := 0
			for _, l := range f.Lines {
				if l.HasCode() {
					code++
				}
			}
			if code <= maxFileLines {
				return 0
			}
			return 1
		},
	},
	{
		ID:        "shape/barrel-file",
		Severity:  finding.Warn,
		Message:   "File is only re-exports. Import from the real module.",
		WholeOnly: true,
		Fn: func(f *source.File) int {
			if f.Lang.Name != "javascript" && f.Lang.Name != "typescript" {
				return 0
			}
			first, n := 0, 0
			for _, l := range f.Lines {
				if !l.HasCode() {
					continue
				}
				if !reExportRe.Match(bytes.TrimSpace(l.Code)) {
					return 0
				}
				if first == 0 {
					first = l.Num
				}
				n++
			}
			if n < 3 {
				return 0
			}
			return first
		},
	},
	{
		ID:       "shape/grab-bag-module",
		Severity: finding.Warn,
		Message:  "Grab-bag module name. Name the file after what it does.",
		Fn: func(f *source.File) int {
			if f.Lang.Kind != lang.KindCode {
				return 0
			}
			base := f.Path
			if i := strings.LastIndexByte(base, '/'); i >= 0 {
				base = base[i+1:]
			}
			if i := strings.IndexByte(base, '.'); i >= 0 {
				base = base[:i]
			}
			switch strings.ToLower(base) {
			case "util", "utils", "helper", "helpers", "common", "misc", "shared", "stuff", "core":
				return 1
			}
			return 0
		},
	},
}

// commentedOutRun finds three or more consecutive comment lines that each look
// like a statement. One such line is weak evidence; three in a row is a block
// somebody commented out and left.
func commentedOutRun(f *source.File) int {
	run, start := 0, 0
	for _, l := range f.Lines {
		if isCommentedCode(l) {
			if run == 0 {
				start = l.Num
			}
			run++
			if run >= 3 {
				return start
			}
			continue
		}
		// A blank line inside a commented-out block does not break it; anything
		// else does.
		if l.Kind != source.KindBlank {
			run, start = 0, 0
		}
	}
	return 0
}

func isCommentedCode(l source.Line) bool {
	return l.Kind == source.KindComment && looksLikeCode(l.Comment) && !looksLikeSentence(l.Comment)
}

const (
	// maxFunctionLines matches funlen, so the native fallback and the adapter
	// agree about where too long becomes too long.
	maxFunctionLines = 80
	maxDepth         = 6
	maxFileLines     = 800
)

var (
	boldRe     = regexp.MustCompile(`\*\*[^*\n]+\*\*`)
	bulletRe   = regexp.MustCompile(`^\s*(?:[-*+]\s+\S|\d+\.\s+\S)`)
	reExportRe = regexp.MustCompile(`^export\s+(?:\*|\{[^}]*\})\s+from\b|^export\s+\{[^}]*\}\s*;?$`)
	funcOpenRe = regexp.MustCompile(
		`(?:^|\s)(?:func\b|function\b|fn\b|def\b|sub\b|=>\s*\{|\b(?:public|private|protected|static|async|override)\s)`)
	pyDefRe = regexp.MustCompile(`^\s*(?:async\s+)?def\s+\w+`)
)

// proseOf joins every line of human language in a file and counts its words.
func proseOf(f *source.File) ([]byte, int) {
	var buf bytes.Buffer
	for _, l := range f.Lines {
		if l.Kind == source.KindFenced || len(l.Comment) == 0 {
			continue
		}
		buf.Write(l.Comment)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), len(bytes.Fields(buf.Bytes()))
}

// A comment this long is one developers keep. In the one survey that asked,
// they deleted most comments of two words and none of thirty.
const keptCommentWords = 30

// Above this share of its words found in the code below, a comment is
// repeating that code. The figure is from a study of comments on methods and
// has not been checked against comments inside them.
const restatingShare = 0.5

var (
	// docMarker opens a comment written for a documentation tool.
	docMarker = regexp.MustCompile(`^\s*(?:/\*\*|///|//!|/\*!)`)
	// publicDecl starts a declaration that other code can see.
	publicDecl = regexp.MustCompile(`^\s*(?:export\b|public\b|protected\b|pub\b|open\b|package\s|func\s+(?:\([^)]*\)\s*)?[A-Z]|(?:type|var|const)\s+[A-Z])`)
	// goExported starts an exported field, method or grouped declaration.
	goExported = regexp.MustCompile(`^\s*[A-Z]\w*\b`)
)

// commentary counts the comment lines the density rules hold against a file,
// and gives the first of them.
//
// A raw count treats every comment line alike, and the evidence says they are
// not alike. A licence header is not commentary. Thirty words of explanation
// are what a reviewer wants more of, and so is the documentation of a public
// name. What is left is the short remark, and any comment at all that mostly
// repeats the line under it, which is what a model adds when it narrates.
func commentary(f *source.File) (count, first int) {
	for i := 0; i < len(f.Lines); i++ {
		if f.Lines[i].Kind != source.KindComment {
			continue
		}
		end := i
		for end+1 < len(f.Lines) && f.Lines[end+1].Kind == source.KindComment && f.Lines[end+1].Num == f.Lines[end].Num+1 {
			end++
		}
		block := f.Lines[i : end+1]
		var next []byte
		if end+1 < len(f.Lines) && f.Lines[end+1].Num == f.Lines[end].Num+1 {
			next = f.Lines[end+1].Code
		}
		if isCommentary(f, block, next) {
			for _, l := range block {
				if len(l.Comment) == 0 {
					continue
				}
				count++
				if first == 0 {
					first = l.Num
				}
			}
		}
		i = end
	}
	return count, first
}

func isCommentary(f *source.File, block []source.Line, next []byte) bool {
	var text bytes.Buffer
	for _, l := range block {
		text.Write(l.Comment)
		text.WriteByte(' ')
	}
	if requiredComment.Match(text.Bytes()) {
		return false
	}
	words := commentWord.FindAll(bytes.ToLower(text.Bytes()), -1)
	if len(words) >= keptCommentWords {
		return false
	}
	if restates(words, next) {
		return true
	}
	documents := docMarker.Match(block[0].Raw) || publicDecl.Match(next) ||
		(f.Lang.Name == "go" && goExported.Match(next))
	return !documents
}

// restates reports whether most of what a comment says is already in the names
// on the line below it.
func restates(words [][]byte, next []byte) bool {
	names := map[string]bool{}
	for _, w := range source.IdentifierWords(next, nil) {
		names[w] = true
		names[singular(w)] = true
	}
	said, repeated := 0, 0
	for _, w := range words {
		s := string(w)
		if stopWords[s] {
			continue
		}
		said++
		if names[s] || names[singular(s)] {
			repeated++
		}
	}
	return said > 0 && float64(repeated) > restatingShare*float64(said)
}

// proseTellIDs are the line rules that are weak evidence one hit at a time and
// are therefore reported as information, then judged here as a rate. They are
// vocabulary with honest technical uses and constructions people also write.
var proseTellIDs = []string{
	"prose/importance-inflation",
	"prose/fake-strong-verbs",
	"prose/binary-contrast",
	"prose/negative-listing",
	"prose/not-only-but-also",
	"prose/connector-slop",
}

// proseTellRules finds those rules in the prose set. It reads the slice and not
// the registry, which is built from this file's rules and cannot be asked for
// them while they are being declared.
var proseTellRules = sync.OnceValue(func() []*Rule {
	var tells []*Rule
	for _, id := range proseTellIDs {
		for _, rule := range proseRules {
			if rule.ID == id {
				tells = append(tells, rule)
			}
		}
	}
	return tells
})

// The two limits a text has to pass before its tells are reported. Nobody has
// published thresholds for engineering prose, so these are a judgement: three
// uses of one tell, or two of one and two of others, in a text short enough
// that they amount to one in every hundred words.
const (
	minTellWeight     = 5
	minTellsPer1000Wd = 10.0
)

// proseTells weighs the tells in a file against its length. The nth use of the
// same tell counts n times, so one binary contrast costs 1 and three cost 6:
// repetition is what separates a habit of the text from a turn of phrase.
func proseTells(f *source.File) int {
	tells := proseTellRules()
	counts := make([]int, len(tells))
	words, first := 0, 0
	for _, l := range f.Lines {
		if l.Kind == source.KindFenced || len(l.Comment) == 0 {
			continue
		}
		words += len(bytes.Fields(l.Comment))
		for i, rule := range tells {
			if rule.re == nil {
				continue
			}
			n := len(rule.re.FindAll(rule.TextFor(l), -1))
			if n > 0 && first == 0 {
				first = l.Num
			}
			counts[i] += n
		}
	}

	weight := 0
	for _, n := range counts {
		weight += n * (n + 1) / 2
	}
	if weight < minTellWeight || float64(weight)/float64(words)*1000 < minTellsPer1000Wd {
		return 0
	}
	return first
}

func per100(n, words int) float64 {
	if words == 0 {
		return 0
	}
	return float64(n) / float64(words) * 100
}

func anchor(f *source.File, pred func(source.Line) bool) int {
	for _, l := range f.Lines {
		if pred(l) {
			return l.Num
		}
	}
	return 0
}

// longestFunction measures the longest function body, by braces where the
// language has them and by indentation where it does not.
func longestFunction(f *source.File) (line, length int) {
	if f.Lang.Braces {
		return longestBraced(f)
	}
	return longestIndented(f)
}

func longestBraced(f *source.File) (int, int) {
	bestLine, bestLen := 0, 0
	for i, l := range f.Lines {
		if !l.HasCode() || !funcOpenRe.Match(l.Code) || !bytes.ContainsRune(l.Code, '(') {
			continue
		}
		depth, opened := 0, false
		for j := i; j < len(f.Lines); j++ {
			code := f.Lines[j].Code
			depth += bytes.Count(code, []byte{'{'}) - bytes.Count(code, []byte{'}'})
			if depth > 0 {
				opened = true
			}
			// A function-typed struct field matches the same pattern as a
			// declaration and never opens a body. Give up rather than run on
			// into whatever the next real function is and measure that.
			if !opened && (j-i > 3 || depth < 0) {
				break
			}
			if !opened || depth > 0 {
				continue
			}
			if n := f.Lines[j].Num - l.Num + 1; n > bestLen {
				bestLine, bestLen = l.Num, n
			}
			break
		}
	}
	return bestLine, bestLen
}

func longestIndented(f *source.File) (int, int) {
	bestLine, bestLen := 0, 0
	for i, l := range f.Lines {
		if !pyDefRe.Match(l.Raw) {
			continue
		}
		base := l.Indent
		end := l.Num
		for j := i + 1; j < len(f.Lines); j++ {
			next := f.Lines[j]
			if next.Kind == source.KindBlank {
				continue
			}
			if next.Indent <= base {
				break
			}
			end = next.Num
		}
		if n := end - l.Num + 1; n > bestLen {
			bestLine, bestLen = l.Num, n
		}
	}
	return bestLine, bestLen
}
