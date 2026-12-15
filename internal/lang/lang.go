// Package lang maps a file path to the language it is written in and to the
// comment syntax that language uses. Everything downstream that has to tell a
// comment from a string literal starts here.
package lang

import (
	"path"
	"strings"
)

// Kind is the broad family a file belongs to. Rules use it to decide whether a
// structural check makes sense: nesting depth means something in Go and nothing
// in YAML, where the nesting is the data.
type Kind uint8

const (
	KindUnknown Kind = iota
	KindCode         // real source: judged on nesting, length, structure
	KindProse        // markdown and friends: the whole file is prose
	KindData         // config, markup, stylesheets: nesting is the data
)

// Lang describes one language's surface syntax.
type Lang struct {
	Name string
	Kind Kind

	// LineComment starts a comment that runs to end of line.
	LineComment []string
	// BlockOpen and BlockClose delimit a multi-line comment. Empty when the
	// language has none.
	BlockOpen  string
	BlockClose string
	// DocQuote is a triple-quote form that behaves as a block comment when it
	// opens a statement (Python). Empty for everything else.
	DocQuote []string

	// Quotes are the string delimiters a comment marker can hide inside.
	Quotes string
	// RawQuote is a delimiter whose contents ignore backslash escapes.
	RawQuote string

	// Braces is true when blocks are delimited by { }. Indent-scoped languages
	// (Python, Nim) are false and get measured by indentation instead.
	Braces bool
}

var (
	cLike = Lang{
		Kind: KindCode, LineComment: []string{"//"}, BlockOpen: "/*", BlockClose: "*/",
		Quotes: "\"'`", RawQuote: "`", Braces: true,
	}
	hashLike = Lang{
		Kind: KindCode, LineComment: []string{"#"}, Quotes: "\"'", Braces: false,
	}
	dashLike = Lang{
		Kind: KindCode, LineComment: []string{"--"}, BlockOpen: "/*", BlockClose: "*/",
		Quotes: "\"'", Braces: true,
	}
	prose = Lang{Kind: KindProse}
	data  = Lang{Kind: KindData, LineComment: []string{"#"}, Quotes: "\"'"}
)

// byExt is the lookup table. A missing extension falls back to a permissive
// language that recognises the three common comment markers.
var byExt = map[string]Lang{}

func def(l Lang, name string, kind Kind, exts ...string) {
	l.Name = name
	if kind != KindUnknown {
		l.Kind = kind
	}
	for _, e := range exts {
		byExt[e] = l
	}
}

func init() {
	defBraceLanguages()
	defIndentLanguages()
	defProseAndMarkup()
}

// defBraceLanguages registers everything whose blocks are delimited by braces
// and whose comments start with two slashes.
func defBraceLanguages() {
	def(cLike, "go", KindCode, "go")
	def(cLike, "javascript", KindCode, "js", "jsx", "mjs", "cjs")
	def(cLike, "typescript", KindCode, "ts", "tsx", "mts", "cts")
	def(cLike, "rust", KindCode, "rs")
	def(cLike, "java", KindCode, "java")
	def(cLike, "kotlin", KindCode, "kt", "kts")
	def(cLike, "scala", KindCode, "scala", "sc")
	def(cLike, "c", KindCode, "c", "h")
	def(cLike, "cpp", KindCode, "cc", "cpp", "cxx", "hpp", "hh", "hxx", "ipp")
	def(cLike, "csharp", KindCode, "cs")
	def(cLike, "swift", KindCode, "swift")
	def(cLike, "objc", KindCode, "m", "mm")
	def(cLike, "php", KindCode, "php")
	def(cLike, "dart", KindCode, "dart")
	def(cLike, "solidity", KindCode, "sol")
	def(cLike, "zig", KindCode, "zig")
	def(cLike, "groovy", KindCode, "groovy", "gradle")
	def(cLike, "protobuf", KindData, "proto")
	def(cLike, "glsl", KindCode, "glsl", "vert", "frag")
	def(cLike, "clojure", KindCode, "clj", "cljs", "cljc")

}

// defIndentLanguages registers the hash-comment family and the two languages
// whose blocks are delimited by indentation.
func defIndentLanguages() {
	py := hashLike
	py.DocQuote = []string{`"""`, "'''"}
	def(py, "python", KindCode, "py", "pyi")

	def(hashLike, "ruby", KindCode, "rb", "rake", "gemspec")
	def(hashLike, "shell", KindCode, "sh", "bash", "zsh", "ksh", "fish")
	def(hashLike, "perl", KindCode, "pl", "pm")
	def(hashLike, "r", KindCode, "r", "R")
	def(hashLike, "julia", KindCode, "jl")
	def(hashLike, "tcl", KindCode, "tcl")
	def(hashLike, "makefile", KindCode, "makefile", "mk")
	def(hashLike, "dockerfile", KindData, "dockerfile")

	nim := hashLike
	nim.DocQuote = []string{`"""`}
	nim.BlockOpen, nim.BlockClose = "#[", "]#"
	def(nim, "nim", KindCode, "nim", "nims", "nimble")

	def(hashLike, "elixir", KindCode, "ex", "exs")
	def(hashLike, "nix", KindData, "nix")
	def(hashLike, "yaml", KindData, "yml", "yaml")
	def(hashLike, "toml", KindData, "toml")
	def(hashLike, "terraform", KindData, "tf", "tfvars")

	def(dashLike, "sql", KindCode, "sql")
	def(dashLike, "lua", KindCode, "lua")
	def(dashLike, "haskell", KindCode, "hs", "lhs")
	def(dashLike, "elm", KindCode, "elm")
	def(dashLike, "ada", KindCode, "adb", "ads")

}

// defProseAndMarkup registers the files that are documentation or data rather
// than code, where nesting is the content and length is not a smell.
func defProseAndMarkup() {
	def(prose, "markdown", KindProse, "md", "mdx", "markdown", "mdown")
	def(prose, "text", KindProse, "txt", "text")
	def(prose, "rst", KindProse, "rst")
	def(prose, "asciidoc", KindProse, "adoc", "asciidoc")
	def(prose, "org", KindProse, "org")

	css := Lang{Kind: KindData, BlockOpen: "/*", BlockClose: "*/", Quotes: "\"'"}
	def(css, "css", KindData, "css", "scss", "sass", "less", "styl")

	html := Lang{Kind: KindData, BlockOpen: "<!--", BlockClose: "-->", Quotes: "\"'"}
	def(html, "html", KindData, "html", "htm", "xhtml", "vue", "svelte")
	def(html, "xml", KindData, "xml", "xsl", "svg", "plist")

	def(Lang{Kind: KindData, Quotes: "\""}, "json", KindData, "json")
	def(Lang{Kind: KindData, LineComment: []string{"//"}, BlockOpen: "/*", BlockClose: "*/", Quotes: "\""},
		"jsonc", KindData, "jsonc", "json5")
}

// fallback recognises the three markers everyone uses. Better a false comment
// than a missed one: prose rules that fire on code text produce noise, and
// noise is what gets a linter ignored.
var fallback = Lang{
	Name: "unknown", Kind: KindUnknown,
	LineComment: []string{"//", "#"}, BlockOpen: "/*", BlockClose: "*/",
	Quotes: "\"'`", RawQuote: "`", Braces: true,
}

// Ext returns the lowercased extension, or the lowercased basename when the
// file has none (Dockerfile, Makefile).
func Ext(p string) string {
	base := strings.ToLower(path.Base(p))
	if i := strings.LastIndexByte(base, '.'); i >= 0 && i < len(base)-1 {
		return base[i+1:]
	}
	return base
}

// Of returns the language for a path.
func Of(p string) Lang {
	if l, ok := byExt[Ext(p)]; ok {
		return l
	}
	return fallback
}

// Named returns the language with the given name, for adapters that need to
// ask "is this file Go" without re-deriving the table.
func Named(p, name string) bool { return Of(p).Name == name }
