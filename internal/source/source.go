// Package source turns a file's bytes into classified lines. Every rule that
// judges human language runs on the comment half of a line and every rule that
// judges structure runs on the code half, so the split has to be right: a `//`
// inside a string literal is not a comment, and a block comment spans lines.
package source

import (
	"bytes"

	"github.com/siddarthkay/slopcop/internal/lang"
)

// Kind is what a line turned out to be.
type Kind uint8

const (
	KindBlank    Kind = iota
	KindCode          // code, no comment
	KindComment       // comment only
	KindTrailing      // code followed by a comment
	KindProse         // a line of a prose file
	KindFenced        // inside a markdown fence: a sample, not prose
)

// Line is one classified line of a file.
type Line struct {
	Num     int
	Raw     []byte
	Code    []byte // the code half, empty for a comment-only line
	Comment []byte // the comment text, marker and padding stripped
	Kind    Kind
	Indent  int // leading whitespace in columns, tab counted as 4
}

// IsComment reports whether the line carries comment text.
func (l Line) IsComment() bool { return l.Kind == KindComment || l.Kind == KindTrailing }

// HasCode reports whether the line carries code.
func (l Line) HasCode() bool { return len(bytes.TrimSpace(l.Code)) > 0 }

// File is a parsed file, or the added lines of one.
type File struct {
	Path  string
	Lang  lang.Lang
	Lines []Line
	// Whole is true when Lines cover the file from line 1 with no gaps. Rules
	// that read structure (function length, barrel file, nesting) refuse to run
	// on a diff hunk, where the missing lines would make every answer a guess.
	Whole bool
	Size  int
}

// Entry is a numbered raw line, used when the caller already knows the line
// numbers because they came out of a diff.
type Entry struct {
	Num  int
	Text []byte
}

// Parse classifies a whole file.
func Parse(path string, content []byte) *File {
	entries := make([]Entry, 0, 1+bytes.Count(content, []byte{'\n'}))
	num := 1
	for len(content) > 0 {
		i := bytes.IndexByte(content, '\n')
		if i < 0 {
			entries = append(entries, Entry{num, content})
			break
		}
		line := content[:i]
		if n := len(line); n > 0 && line[n-1] == '\r' {
			line = line[:n-1]
		}
		entries = append(entries, Entry{num, line})
		content = content[i+1:]
		num++
	}
	f := ParseEntries(path, entries)
	f.Whole = true
	return f
}

// ParseEntries classifies a set of numbered lines. Block-comment and fence
// state still carries forward, which is the best that can be done when the
// lines in between were never shown to us.
func ParseEntries(path string, entries []Entry) *File {
	l := lang.Of(path)
	f := &File{Path: path, Lang: l, Lines: make([]Line, 0, len(entries))}

	st := state{lang: l}
	for _, e := range entries {
		f.Size += len(e.Text) + 1
		f.Lines = append(f.Lines, st.classify(e))
	}
	return f
}

type state struct {
	lang    lang.Lang
	inBlock bool
	inDoc   string // the triple-quote that opened an unterminated docstring
	// inRaw is the delimiter of a raw string literal left open at the end of a
	// line. Go backticks and their equivalents span lines, and everything
	// inside one is data: a `//` in there is not a comment, and a sentence in
	// there is not prose. Without this, every test fixture written as a raw
	// string gets judged as if it were source.
	inRaw    byte
	inFence  bool
	fenceTag []byte
}

func (s *state) classify(e Entry) Line {
	raw := e.Text
	ln := Line{Num: e.Num, Raw: raw, Indent: indentOf(raw)}
	trimmed := bytes.TrimSpace(raw)

	if len(trimmed) == 0 {
		ln.Kind = KindBlank
		return ln
	}

	if s.lang.Kind == lang.KindProse {
		return s.classifyProse(ln, trimmed)
	}
	return s.classifyCode(ln, raw)
}

var fences = [][]byte{[]byte("```"), []byte("~~~")}

func (s *state) classifyProse(ln Line, trimmed []byte) Line {
	for _, fence := range fences {
		if !bytes.HasPrefix(trimmed, fence) {
			continue
		}
		if s.inFence && bytes.Equal(s.fenceTag, fence) {
			s.inFence = false
			s.fenceTag = nil
		} else if !s.inFence {
			s.inFence = true
			s.fenceTag = fence
		}
		ln.Kind = KindFenced
		return ln
	}
	if s.inFence {
		ln.Kind = KindFenced
		ln.Code = ln.Raw
		return ln
	}
	ln.Kind = KindProse
	ln.Comment = trimmed
	return ln
}

func (s *state) classifyCode(ln Line, raw []byte) Line {
	if s.inBlock {
		return s.continueBlock(ln, raw)
	}
	if s.inRaw != 0 {
		return s.continueRaw(ln, raw)
	}
	if s.inDoc != "" {
		return s.continueDoc(ln, raw)
	}
	return s.freshLine(ln, raw)
}

// continueBlock finishes a block comment left open by an earlier line.
func (s *state) continueBlock(ln Line, raw []byte) Line {
	{
		close := []byte(s.lang.BlockClose)
		if i := bytes.Index(raw, close); i >= 0 {
			s.inBlock = false
			ln.Kind = KindComment
			ln.Comment = stripDoc(raw[:i])
			rest := raw[i+len(close):]
			if len(bytes.TrimSpace(rest)) > 0 {
				ln.Kind = KindTrailing
				ln.Code = rest
			}
			return ln
		}
		ln.Kind = KindComment
		ln.Comment = stripDoc(raw)
		return ln
	}
}

// continueRaw finishes a raw string literal left open by an earlier line.
func (s *state) continueRaw(ln Line, raw []byte) Line {
	{
		i := bytes.IndexByte(raw, s.inRaw)
		if i < 0 {
			ln.Kind = KindCode
			ln.Code = raw
			return ln
		}
		s.inRaw = 0
		// The rest of the line after the closing delimiter is ordinary code and
		// may still open a comment.
		tail := s.classifyCode(Line{Num: ln.Num, Raw: raw[i+1:], Indent: ln.Indent}, raw[i+1:])
		ln.Kind = KindCode
		ln.Code = raw
		if tail.IsComment() {
			ln.Kind = KindTrailing
			ln.Comment = tail.Comment
		}
		return ln
	}
}

// continueDoc finishes a docstring left open by an earlier line.
func (s *state) continueDoc(ln Line, raw []byte) Line {
	{
		quote := []byte(s.inDoc)
		if i := bytes.Index(raw, quote); i >= 0 {
			s.inDoc = ""
			ln.Kind = KindComment
			ln.Comment = bytes.TrimSpace(raw[:i])
			return ln
		}
		ln.Kind = KindComment
		ln.Comment = bytes.TrimSpace(raw)
		return ln
	}
}

// freshLine classifies a line that starts outside any comment or literal.
func (s *state) freshLine(ln Line, raw []byte) Line {
	at, marker := s.findMarker(raw)
	if at < 0 {
		ln.Kind = KindCode
		ln.Code = raw
		return ln
	}

	before := raw[:at]
	rest := raw[at:]

	switch marker {
	case markerLine:
		ln.Comment = stripLineMarker(rest, s.lang.LineComment)
	case markerBlock:
		body := rest[len(s.lang.BlockOpen):]
		close := []byte(s.lang.BlockClose)
		if i := bytes.Index(body, close); i >= 0 {
			ln.Comment = bytes.TrimSpace(body[:i])
			tail := body[i+len(close):]
			if len(bytes.TrimSpace(tail)) > 0 {
				before = append(append([]byte{}, before...), tail...)
			}
		} else {
			s.inBlock = true
			ln.Comment = bytes.TrimSpace(body)
		}
	case markerDoc:
		quote := s.docAt(rest)
		body := rest[len(quote):]
		if i := bytes.Index(body, []byte(quote)); i >= 0 {
			ln.Comment = bytes.TrimSpace(body[:i])
		} else {
			s.inDoc = quote
			ln.Comment = bytes.TrimSpace(body)
		}
	}

	if len(bytes.TrimSpace(before)) > 0 {
		ln.Kind = KindTrailing
		ln.Code = before
	} else {
		ln.Kind = KindComment
	}
	return ln
}

type markerKind uint8

const (
	markerLine markerKind = iota
	markerBlock
	markerDoc
)

// findMarker returns the offset of the first comment marker that is not inside
// a string literal, and which kind it is.
func (s *state) findMarker(raw []byte) (int, markerKind) {
	var scan stringScanner

	for i := 0; i < len(raw); i++ {
		// Inside a literal nothing can start a comment, so the scanner gets the
		// byte and the marker check never sees it. Outside one the marker check
		// goes first: a docstring opens with the same quote the scanner would
		// otherwise take for the start of a plain string.
		if !scan.inside() {
			if at, kind, found := s.markerAt(raw, i); found {
				return at, kind
			}
		}
		scan.consume(s.lang, raw[i])
	}
	// A raw string still open at the end of the line runs into the next one.
	if scan.raw {
		s.inRaw = scan.quote
	}
	return -1, markerLine
}

// stringScanner tracks whether the current byte is inside a string literal.
type stringScanner struct {
	quote  byte
	raw    bool
	escape bool
}

// inside reports whether the scanner is within a string literal.
func (sc *stringScanner) inside() bool { return sc.quote != 0 || sc.escape }

// consume advances the scanner by one byte.
func (sc *stringScanner) consume(l lang.Lang, c byte) {
	if sc.escape {
		sc.escape = false
		return
	}
	if sc.quote != 0 {
		switch {
		case !sc.raw && c == '\\':
			sc.escape = true
		case c == sc.quote:
			sc.quote, sc.raw = 0, false
		}
		return
	}
	if l.Quotes != "" && indexByteString(l.Quotes, c) >= 0 {
		sc.quote = c
		sc.raw = l.RawQuote != "" && indexByteString(l.RawQuote, c) >= 0
	}
}

// markerAt reports whether a comment starts at this offset.
func (s *state) markerAt(raw []byte, i int) (int, markerKind, bool) {
	l := s.lang

	// A triple quote at the start of a statement opens a docstring. It has to
	// be recognised before anything else, since it also begins with a quote.
	for _, q := range l.DocQuote {
		if hasPrefixAt(raw, i, q) && len(bytes.TrimSpace(raw[:i])) == 0 {
			return i, markerDoc, true
		}
	}
	if l.BlockOpen != "" && hasPrefixAt(raw, i, l.BlockOpen) {
		return i, markerBlock, true
	}
	for _, m := range l.LineComment {
		if hasPrefixAt(raw, i, m) && !(m == "#" && notAComment(raw, i)) {
			return i, markerLine, true
		}
	}
	return 0, markerLine, false
}

func (s *state) docAt(rest []byte) string {
	for _, q := range s.lang.DocQuote {
		if bytes.HasPrefix(rest, []byte(q)) {
			return q
		}
	}
	return ""
}

// notAComment guards the hash marker against shebangs and the C preprocessor,
// which are code that happens to start with the same byte.
func notAComment(raw []byte, i int) bool {
	rest := raw[i+1:]
	if len(rest) > 0 && rest[0] == '!' && i == 0 {
		return true
	}
	for _, d := range [][]byte{
		[]byte("include"), []byte("define"), []byte("pragma"), []byte("ifdef"),
		[]byte("ifndef"), []byte("endif"), []byte("undef"), []byte("elif"),
	} {
		if bytes.HasPrefix(bytes.TrimLeft(rest, " \t"), d) {
			return true
		}
	}
	return false
}

// stripLineMarker removes the marker and any repeats of it, so `///` and `####`
// read the same as `//` and `#`.
func stripLineMarker(rest []byte, markers []string) []byte {
	for _, m := range markers {
		if !bytes.HasPrefix(rest, []byte(m)) {
			continue
		}
		body := rest
		for bytes.HasPrefix(body, []byte(m)) {
			body = body[len(m):]
		}
		// An odd number of slashes, or a row of hashes, leaves one marker
		// character behind. It is decoration, not content.
		for len(body) > 0 && body[0] == m[len(m)-1] {
			body = body[1:]
		}
		return bytes.TrimSpace(body)
	}
	return bytes.TrimSpace(rest)
}

// stripDoc removes the leading star of a javadoc/jsdoc continuation line.
func stripDoc(b []byte) []byte {
	t := bytes.TrimSpace(b)
	if len(t) > 0 && t[0] == '*' && !bytes.HasPrefix(t, []byte("*/")) {
		return bytes.TrimSpace(t[1:])
	}
	return t
}

func hasPrefixAt(b []byte, i int, s string) bool {
	if i+len(s) > len(b) {
		return false
	}
	return string(b[i:i+len(s)]) == s
}

func indexByteString(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

func indentOf(raw []byte) int {
	n := 0
	for _, c := range raw {
		switch c {
		case ' ':
			n++
		case '\t':
			n += 4
		default:
			return n
		}
	}
	return n
}

// IndentUnit is the file's own indentation step. A two-space file nests twice
// as fast per column as a four-space one, so depth is measured in units rather
// than columns.
//
// It is the commonest increase from one line to the next, not the smallest
// indent in the file: a raw string constant or a wrapped argument list is
// indented for reasons that have nothing to do with block structure, and the
// minimum would take its width for the whole file's.
func (f *File) IndentUnit() int {
	steps := map[int]int{}
	prev := 0
	for _, l := range f.Lines {
		if l.Kind == KindBlank {
			continue
		}
		if d := l.Indent - prev; d > 0 && d <= 8 {
			steps[d]++
		}
		prev = l.Indent
	}

	best, count := 0, 0
	for step, n := range steps {
		if n > count || (n == count && step < best) {
			best, count = step, n
		}
	}
	if best == 0 {
		return 4
	}
	return best
}

// IdentifierWords splits the identifiers on a line into their component words:
// getUserName becomes get, user, name.
func IdentifierWords(code []byte, out []string) []string {
	out = out[:0]
	i := 0
	for i < len(code) {
		if !isIdentStart(code[i]) {
			i++
			continue
		}
		j := i
		for j < len(code) && isIdentPart(code[j]) {
			j++
		}
		out = appendCamelWords(out, code[i:j])
		i = j
	}
	return out
}

func appendCamelWords(out []string, ident []byte) []string {
	start := 0
	for i := 1; i <= len(ident); i++ {
		boundary := i == len(ident) ||
			ident[i] == '_' || ident[i] == '$' ||
			(isUpper(ident[i]) && (isLower(ident[i-1]) || isDigit(ident[i-1])))
		if !boundary {
			continue
		}
		if word := ident[start:i]; len(word) > 0 {
			out = append(out, string(bytes.ToLower(word)))
		}
		start = i
		for start < len(ident) && (ident[start] == '_' || ident[start] == '$') {
			start++
			i = start
		}
	}
	return out
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
func isIdentPart(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }
func isUpper(c byte) bool     { return c >= 'A' && c <= 'Z' }
func isLower(c byte) bool     { return c >= 'a' && c <= 'z' }
func isDigit(c byte) bool     { return c >= '0' && c <= '9' }
