package rules

import (
	"bytes"
	"regexp"

	"github.com/siddarthkay/slopcop/internal/finding"
	"github.com/siddarthkay/slopcop/internal/source"
)

// Comment rules judge what a comment is for. External linters are good at
// comment *form* — godot wants a full stop, gocritic wants a space after the
// slashes — and blind to comment *worth*. These cover the gap: a comment that
// restates the line under it, labels a section the code already names, or draws
// a box around a heading is noise a reviewer has to read past.

// stopWords are the words that carry no information when deciding whether a
// comment says anything the code does not.
var stopWords = map[string]bool{
	"the": true, "a": true, "an": true, "this": true, "that": true, "is": true,
	"are": true, "was": true, "of": true, "to": true, "for": true, "and": true,
	"or": true, "it": true, "in": true, "on": true, "with": true, "we": true,
	"you": true, "here": true, "now": true, "then": true, "so": true, "if": true,
	"as": true, "by": true, "at": true, "from": true, "be": true, "will": true,
	"its": true, "all": true, "any": true, "new": true, "into": true, "each": true,
	"our": true, "us": true, "do": true, "does": true, "up": true, "out": true,
}

var wordRe = regexp.MustCompile(`[A-Za-z]+`)

var commentRules = []*Rule{
	{
		ID:       "comment/redundant",
		Severity: finding.Warn,
		Target:   Comment,
		Message:  "Comment restates the next line. Delete it.",
		Fn: func(c *Ctx) bool {
			next := c.CodeAt(1)
			if len(bytes.TrimSpace(next)) == 0 {
				return false
			}
			words := wordRe.FindAll(bytes.ToLower(c.Text), -1)
			kept := words[:0]
			for _, w := range words {
				if !stopWords[string(w)] {
					kept = append(kept, w)
				}
			}
			if len(kept) == 0 || len(kept) > 6 {
				return false
			}
			ident := map[string]bool{}
			for _, w := range c.Words(next) {
				ident[w] = true
				ident[singular(w)] = true
			}
			for _, w := range kept {
				s := string(w)
				if !ident[s] && !ident[singular(s)] && !ident[s+"s"] {
					return false
				}
			}
			return true
		},
	},
	{
		ID:       "comment/section-label",
		Severity: finding.Warn,
		Target:   Comment,
		Message:  "Section label comment. The code below already says this.",
		Lits: []string{
			"imports", "import", "constants", "constant", "types", "interfaces",
			"helper", "helpers", "utilities", "utility", "main", "exports", "constructor", "getters",
			"setters", "variables", "error handling", "initialization",
			"initialisation", "cleanup", "entry point", "public api", "private methods",
			"public methods", "state", "props", "hooks", "styles", "globals",
		},
		Pattern: `(?i)^(?:imports?|constants?|types?|interfaces?|(?:helper|utility|util)s?(?: (?:functions?|methods?))?|utilities|main(?: function)?|exports?|constructors?|getters?|setters?|variables?|globals?|error handling|initiali[sz]ation|cleanup|entry point|public api|(?:public|private) methods|state|props|hooks|styles)[.:]?$`,
		Hits:    []string{"Imports", "Error handling:", "Helper functions."},
		Misses:  []string{"Imports are resolved relative to the module root."},
	},
	{
		ID:       "comment/narration",
		Severity: finding.Warn,
		Target:   Comment,
		Message:  "Narration comment. Explain why, not what.",
		Lits: []string{
			"step", "first", "second", "third", "next", "then", "finally", "lastly",
			"now we", "now you", "now let", "loop through", "loop over", "iterate over",
			"iterate through", "check if", "return the result", "create a new",
			"create the new", "initialize the", "initialise the", "set the", "get the",
			"call the",
		},
		Fn: func(c *Ctx) bool {
			if !narrationRe.Match(c.Text) {
				return false
			}
			// A narration comment says what the next line does. One that also
			// says why is doing the job a comment is for, and is left alone.
			return len(bytes.Fields(c.Text)) <= 8 && !reasonRe.Match(c.Text)
		},
		Hits: []string{
			"Step 1: open the file",
			"Now we write the header",
			"Loop through the entries",
		},
		Misses: []string{
			"Check if the file exists first, because Open reports ENOENT lazily.",
			"Next available id, so the caller can preallocate.",
		},
	},
	{
		ID:       "comment/banner",
		Severity: finding.Warn,
		Target:   Comment,
		Message:  "Decorative banner comment. Delete it.",
		Lits:     []string{"==", "--", "**", "__", "~~", "##", "──", "━━", "││"},
		Pattern:  `^(?:[=\-*_#~─━]{6,}$|[=\-*_~─━]{2,}[^=\-*_~─━\n]{1,60}[=\-*_~─━]{3,}$)`,
		Hits: []string{
			"========================================",
			"=========== HELPER FUNCTIONS ===========",
			"---------------- setup -----------------",
		},
		Misses: []string{
			"see RFC 7231 -- section 6.5.1",
			"--force skips the confirmation",
		},
	},
	{
		ID:       "comment/end-of-block-label",
		Severity: finding.Warn,
		Target:   Comment,
		Message:  "End-of-block label. Shorten the block instead.",
		Lits:     []string{"end of", "end if", "end for", "end while", "end func", "end class", "endif", "endfor"},
		Pattern:  `(?i)^(?:end (?:of |the )?(?:if|for|while|loop|function|func|method|class|block|switch|try)\b|endif|endfor|endwhile)`,
		Hits:     []string{"end of function", "End if"},
		Misses:   []string{"end of file is signalled by a zero read"},
	},
	{
		ID:       "comment/commented-out-code",
		Severity: finding.Warn,
		Target:   Comment,
		Message:  "Commented-out code. Git remembers it. Delete it.",
		Fn: func(c *Ctx) bool {
			// A single suspicious line is weak evidence on its own; the file
			// rule catches runs. This one only fires on the unambiguous shapes.
			return looksLikeCode(c.Text) && !looksLikeSentence(c.Text)
		},
		Hits: []string{
			"const timeout = 30;",
			"foo.bar(baz);",
			"return nil, err",
		},
		Misses: []string{
			"the timeout is 30 seconds",
			"Returns nil when the key is absent.",
		},
	},
	{
		ID:       "comment/restates-signature",
		Severity: finding.Warn,
		Target:   Comment,
		Message:  "Doc line restates the parameter name. Say what it must contain.",
		Lits:     []string{"@param", "@returns", "@return", ":param", ":return", "param:"},
		Fn: func(c *Ctx) bool {
			m := docParamRe.FindSubmatch(c.Text)
			if m == nil {
				return false
			}
			name, desc := bytes.ToLower(m[1]), bytes.ToLower(m[2])
			desc = bytes.TrimLeft(desc, " \t-:")
			desc = bytes.TrimPrefix(desc, []byte("the "))
			desc = bytes.TrimPrefix(desc, []byte("a "))
			desc = bytes.TrimRight(desc, ". \t")
			if len(desc) == 0 {
				return true
			}
			return bytes.Equal(desc, name) ||
				bytes.Equal(desc, spaceCamel(name)) ||
				bytes.Equal(bytes.ReplaceAll(desc, []byte(" "), nil), name)
		},
		Hits:   []string{"@param userId The user id", "@param timeout the timeout"},
		Misses: []string{"@param timeout how long to wait before giving up"},
	},
	{
		ID:       "comment/history",
		Severity: finding.Warn,
		Target:   Comment,
		Message:  "Change history in a comment. Git already has it.",
		Lits: []string{
			"modified by", "modified on", "last modified", "updated by", "updated on",
			"added by", "changed by", "revision history", "changelog:", "author:",
			"created by", "created on", "date:",
		},
		Pattern: `(?i)^(?:(?:last )?(?:modified|updated|created|changed|added)(?: by| on)?\s*:|revision history|changelog\s*:|authors?\s*:|date\s*:)`,
		Hits:    []string{"Last modified: 2024-01-03 by jane", "Revision history"},
		Misses:  []string{"updated by the reconciler once the lease renews"},
	},
	{
		ID:       "comment/todo-unowned",
		Severity: finding.Warn,
		Target:   Comment,
		Message:  "TODO with no owner and no issue. Link one or delete it.",
		Lits:     []string{"todo", "fixme", "hack", "xxx"},
		Fn: func(c *Ctx) bool {
			at := todoRe.FindIndex(c.Text)
			if at == nil {
				return false
			}
			// An owner in parentheses or an issue reference anywhere in the
			// comment makes the marker actionable. Nothing else does.
			rest := c.Text[at[1]:]
			if len(rest) > 0 && (rest[0] == '(' || rest[0] == '[' || rest[0] == '<' || rest[0] == '@') {
				return false
			}
			return !issueRefRe.Match(c.Text)
		},
		Hits:   []string{"TODO handle the empty case", "FIXME: this is wrong"},
		Misses: []string{"TODO(alice): handle the empty case", "TODO: drop the shim, see #412"},
	},
	{
		ID:       "comment/emoji",
		Severity: finding.Warn,
		Target:   Comment,
		Message:  "Emoji in a code comment. Remove it.",
		Fn:       func(c *Ctx) bool { return HasEmoji(c.Text) },
		Hits:     []string{"fast path ⚡"},
		Misses:   []string{"fast path"},
	},
	{
		ID:       "comment/obvious-close",
		Severity: finding.Info,
		Target:   Comment,
		Message:  "Comment adds nothing to the statement it sits on.",
		Lits:     []string{"increment", "decrement", "return", "loop", "assign", "declare", "define"},
		Pattern:  `(?i)^(?:increment|decrement|assign|declare|define|instantiate)\s+\w+$|^return\s+\w+$`,
		Hits:     []string{"increment i", "return err"},
		Misses:   []string{"return err so the caller can retry"},
	},
}

var (
	docParamRe = regexp.MustCompile(`(?i)^[*\s]*(?:@param|:param)\s+(?:\{[^}]*\}\s*)?(\w+)\s*(.*)$`)
	todoRe     = regexp.MustCompile(`(?i)\b(?:TODO|FIXME|HACK|XXX)\b`)
	// An issue number, a tracker key or a URL: any of them means somebody can
	// find out what this was about.
	issueRefRe  = regexp.MustCompile(`#\d+|https?://|\b[A-Z][A-Z0-9]+-\d+\b`)
	narrationRe = regexp.MustCompile(`(?i)^(?:step\s*\d+[.:)]|(?:first|second|third|next|then|finally|lastly),?\s+(?:we|you|let'?s)\b|now (?:we|you|let'?s)\b|(?:loop|iterate) (?:through|over)\b|check if\b|return the result\b|(?:create|initiali[sz]e|set|get|call) (?:a|the) new\b)`)
	// A comment that gives a reason is not narration, whatever it opens with.
	reasonRe = regexp.MustCompile(`(?i)\b(?:because|since|so that|otherwise|to avoid|in order to|which is why|as it|due to)\b`)
)

// looksLikeCode recognises the shapes a statement takes. It is deliberately
// narrow: prose that happens to end in a semicolon is rare, prose that happens
// to be a valid assignment is rarer.
var codeShapes = regexp.MustCompile(
	`^(?:` +
		`(?:const|let|var|def|func|fn|class|struct|type|public|private|protected|import|from|package|return|if|for|while|switch|case|else)\b.*[;{:)\]]$` +
		`|[\w.$\]]+\s*(?::=|=[^=~>])[^=].*[;,]?$` +
		`|[\w.$]+\s*\([^)]*\)\s*[;,]?$` +
		`|[)}\]]+[;,]?$` +
		`|(?:return|throw|raise|yield|panic)\s+[\w.$"'(\[].*$` +
		`)`)

// sentenceTail is the punctuation and shape of written English. A line with it
// is a sentence even when it also looks like a call.
var sentenceTail = regexp.MustCompile(`(?:[a-z]\s+(?:the|a|an|is|are|to|of|and|or|when|because|so|that|which|if)\s|\.\s+[A-Z]|[a-z]\.$)`)

func looksLikeCode(text []byte) bool {
	t := bytes.TrimSpace(text)
	if len(t) < 4 || len(t) > 200 {
		return false
	}
	return codeShapes.Match(t)
}

func looksLikeSentence(text []byte) bool {
	return sentenceTail.Match(bytes.TrimSpace(text))
}

func singular(w string) string {
	if len(w) > 3 && w[len(w)-1] == 's' {
		return w[:len(w)-1]
	}
	return w
}

// spaceCamel turns "userid" style descriptions into a comparable form for the
// signature-restatement rule: "user id" and "userId" are the same claim.
func spaceCamel(name []byte) []byte {
	out := source.IdentifierWords(name, nil)
	if len(out) == 0 {
		return name
	}
	joined := out[0]
	for _, w := range out[1:] {
		joined += " " + w
	}
	return []byte(joined)
}
