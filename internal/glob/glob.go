// Package glob matches repository paths against ignore patterns. Patterns are
// compiled to regular expressions once and reused, because a scan asks the same
// twenty questions about every one of a hundred thousand paths.
package glob

import (
	"regexp"
	"strings"
	"sync"
)

// Set is a compiled list of patterns.
type Set struct {
	res      []*regexp.Regexp
	patterns []string
}

var cache sync.Map // pattern -> *regexp.Regexp

// Compile builds a set. An invalid pattern is impossible: every input is
// escaped before it becomes a regular expression.
func Compile(patterns []string) *Set {
	s := &Set{patterns: patterns}
	for _, p := range patterns {
		s.res = append(s.res, compileOne(p))
	}
	return s
}

// Match reports whether the path matches any pattern in the set.
func (s *Set) Match(path string) bool {
	if s == nil {
		return false
	}
	for _, re := range s.res {
		if re.MatchString(path) {
			return true
		}
	}
	return false
}

// Which returns the first pattern that matched, for explaining a skip.
func (s *Set) Which(path string) string {
	if s == nil {
		return ""
	}
	for i, re := range s.res {
		if re.MatchString(path) {
			return s.patterns[i]
		}
	}
	return ""
}

// Len is the number of patterns.
func (s *Set) Len() int {
	if s == nil {
		return 0
	}
	return len(s.res)
}

// Patterns returns the source patterns.
func (s *Set) Patterns() []string {
	if s == nil {
		return nil
	}
	return s.patterns
}

func compileOne(pattern string) *regexp.Regexp {
	if cached, ok := cache.Load(pattern); ok {
		return cached.(*regexp.Regexp)
	}
	re := regexp.MustCompile("^" + translate(pattern) + "$")
	cache.Store(pattern, re)
	return re
}

// translate turns a glob into a regular expression.
//
//	**/   spans any number of directories, including none
//	**    spans anything at all
//	*     spans anything but a slash
//	?     is exactly one character that is not a slash
//	[...] is a character class, passed through
//	{a,b} is an alternation
//
// A pattern with no slash and no wildcard also matches at any depth, so
// "node_modules" behaves the way everyone expects it to.
func translate(pattern string) string {
	if !strings.ContainsAny(pattern, "*?[/{") {
		return `(?:.*/)?` + regexp.QuoteMeta(pattern) + `(?:/.*)?`
	}
	// A bare directory pattern matches the directory and everything under it.
	suffix := ""
	if strings.HasSuffix(pattern, "/") {
		pattern = strings.TrimSuffix(pattern, "/")
		suffix = `(?:/.*)?`
	}

	var b strings.Builder
	inClass := false
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		if inClass {
			b.WriteByte(c)
			if c == ']' {
				inClass = false
			}
			continue
		}
		switch c {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				if i+2 < len(pattern) && pattern[i+2] == '/' {
					b.WriteString(`(?:.*/)?`)
					i += 2
				} else {
					b.WriteString(`.*`)
					i++
				}
				continue
			}
			b.WriteString(`[^/]*`)
		case '?':
			b.WriteString(`[^/]`)
		case '[':
			inClass = true
			b.WriteByte(c)
		case '{':
			b.WriteString(`(?:`)
		case '}':
			b.WriteString(`)`)
		case ',':
			b.WriteString(`|`)
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	return b.String() + suffix
}
