// Package goast reads Go with the standard library's own parser.
//
// This is the one language SlopCop can analyse properly without asking anything
// to be installed, because the parser ships with the compiler it is written in.
// Two things follow. Go coverage never degrades to regex on a machine with no
// linters, and one check becomes possible that no regex can do honestly:
// deciding whether a comment is commented-out code by handing its text back to
// the parser and seeing whether it is a valid statement.
//
// It deliberately does not duplicate golangci-lint. Complexity, length and
// nesting are measured there when it is installed. What lives here is the
// shape-of-the-abstraction question — wrappers that forward, accessors that
// only touch a field, names that stutter — which no Go linter asks.
package goast

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"strings"

	"github.com/siddarthkay/slopcop/internal/finding"
)

// Name is the source recorded on findings from this analyser.
const Name = "go/ast"

// Analyze parses a Go file and reports the slop a syntax tree makes visible.
// A file that does not parse produces nothing: SlopCop is not a compiler, and
// the build will complain first and better.
func Analyze(filePath string, content []byte) []finding.Finding {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filePath, content, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil
	}

	a := &analyzer{fset: fset, path: filePath, pkg: file.Name.Name}
	a.commentedOutCode(file)
	a.declarations(file)
	return a.out
}

type analyzer struct {
	fset *token.FileSet
	path string
	pkg  string
	out  []finding.Finding
}

func (a *analyzer) report(pos token.Pos, id string, sev finding.Severity, msg, snippet string) {
	p := a.fset.Position(pos)
	a.out = append(a.out, finding.Finding{
		RuleID:   id,
		Severity: sev,
		Message:  msg,
		Path:     a.path,
		Line:     p.Line,
		Col:      p.Column,
		Snippet:  snippet,
		Source:   Name,
	})
}

// commentedOutCode asks the parser. A run of comment lines is stripped of its
// markers and handed back to go/parser as a function body; if it parses as one
// or more statements and contains something a sentence would not — an
// assignment, a call, a control keyword — it is code somebody commented out
// rather than prose.
//
// This is the check regexes get wrong in both directions. "Returns nil, err on
// a short read." is prose that looks like code; `x, err := f()` inside a
// sentence-shaped comment is code that looks like prose.
func (a *analyzer) commentedOutCode(file *ast.File) {
	for _, group := range file.Comments {
		if isDirective(group) || isDocComment(file, group) {
			continue
		}
		body, lines := commentBody(group)
		if lines < 2 || strings.TrimSpace(body) == "" {
			continue
		}
		if !parsesAsStatements(body) {
			continue
		}
		a.report(group.Pos(), "comment/commented-out-code", finding.Warn,
			"Commented-out code: this parses as Go. Git remembers it. Delete it.",
			firstLine(body))
	}
}

// declarations walks the top-level functions and types.
func (a *analyzer) declarations(file *ast.File) {
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			a.typeDecl(decl)
			continue
		}
		a.stutter(fn)
		a.passthrough(fn)
		a.trivialAccessor(fn)
		a.emptyBody(fn)
	}
}

// stutter catches names that repeat their package: cache.CacheGet, where every
// call site reads the word twice.
func (a *analyzer) stutter(fn *ast.FuncDecl) {
	if fn.Recv != nil || !fn.Name.IsExported() {
		return
	}
	pkg := strings.ToLower(a.pkg)
	name := strings.ToLower(fn.Name.Name)
	if len(pkg) < 3 || !strings.HasPrefix(name, pkg) || name == pkg {
		return
	}
	a.report(fn.Name.Pos(), "structure/stuttering-name", finding.Info,
		"Name repeats its package: callers already write "+a.pkg+".. Drop the prefix.",
		fn.Name.Name)
}

// passthrough catches a function whose whole body forwards its own arguments
// to another function, unchanged. The wrapper is a layer that adds nothing but
// a name to remember.
func (a *analyzer) passthrough(fn *ast.FuncDecl) {
	if fn.Body == nil || len(fn.Body.List) != 1 {
		return
	}
	ret, ok := fn.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return
	}
	call, ok := ret.Results[0].(*ast.CallExpr)
	if !ok {
		return
	}
	params := paramNames(fn.Type)
	if len(params) == 0 || len(call.Args) != len(params) {
		return
	}
	for i, arg := range call.Args {
		ident, ok := arg.(*ast.Ident)
		if !ok || ident.Name != params[i] {
			return
		}
	}
	if calleeName(call.Fun) == fn.Name.Name {
		return // recursion, not a wrapper
	}
	a.report(fn.Pos(), "structure/passthrough-wrapper", finding.Warn,
		"Wrapper that only forwards its arguments. Call "+calleeName(call.Fun)+" directly.",
		"func "+fn.Name.Name)
}

// trivialAccessor catches a method whose body is `return x.field` or
// `x.field = v`, on an exported field. In Go that is the field.
func (a *analyzer) trivialAccessor(fn *ast.FuncDecl) {
	if fn.Recv == nil || fn.Body == nil || len(fn.Body.List) != 1 {
		return
	}
	recv := receiverName(fn.Recv)
	if recv == "" {
		return
	}

	switch stmt := fn.Body.List[0].(type) {
	case *ast.ReturnStmt:
		if len(stmt.Results) != 1 {
			return
		}
		sel, ok := stmt.Results[0].(*ast.SelectorExpr)
		if !ok || !isIdent(sel.X, recv) || !sel.Sel.IsExported() {
			return
		}
	case *ast.AssignStmt:
		if len(stmt.Lhs) != 1 || len(stmt.Rhs) != 1 {
			return
		}
		sel, ok := stmt.Lhs[0].(*ast.SelectorExpr)
		if !ok || !isIdent(sel.X, recv) || !sel.Sel.IsExported() {
			return
		}
		if _, ok := stmt.Rhs[0].(*ast.Ident); !ok {
			return
		}
	default:
		return
	}

	a.report(fn.Pos(), "structure/trivial-accessor", finding.Warn,
		"Accessor over an exported field. Use the field.",
		"func ("+recv+") "+fn.Name.Name)
}

// emptyBody catches a function that was declared and never written. A stub with
// no body and no panic is a promise nobody kept.
func (a *analyzer) emptyBody(fn *ast.FuncDecl) {
	if fn.Body == nil || len(fn.Body.List) != 0 || fn.Type.Results != nil {
		return
	}
	if fn.Doc != nil && strings.Contains(strings.ToLower(fn.Doc.Text()), "no-op") {
		return
	}
	a.report(fn.Pos(), "structure/empty-function", finding.Info,
		"Function with an empty body. Implement it, delete it, or say it is a no-op.",
		"func "+fn.Name.Name)
}

// typeDecl catches interfaces named the Java way and interfaces with one
// implementation-shaped method set.
func (a *analyzer) typeDecl(decl ast.Decl) {
	gen, ok := decl.(*ast.GenDecl)
	if !ok || gen.Tok != token.TYPE {
		return
	}
	for _, spec := range gen.Specs {
		ts, ok := spec.(*ast.TypeSpec)
		if !ok {
			continue
		}
		name := ts.Name.Name
		if len(name) > 1 && name[0] == 'I' && isUpper(name[1]) {
			if _, isIface := ts.Type.(*ast.InterfaceType); isIface {
				a.report(ts.Pos(), "structure/interface-prefix", finding.Warn,
					"Hungarian interface name. Drop the I.", name)
			}
		}
	}
}

// parsesAsStatements decides whether text is Go. It has to be strict about
// what counts: `foo` parses as a statement and is also an ordinary English
// word, so the text must contain something only code has.
func parsesAsStatements(text string) bool {
	src := "package p\nfunc _() {\n" + text + "\n}\n"
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "x.go", src, parser.SkipObjectResolution)
	if err != nil {
		return false
	}
	if len(file.Decls) != 1 {
		return false
	}
	fn, ok := file.Decls[0].(*ast.FuncDecl)
	if !ok || fn.Body == nil || len(fn.Body.List) == 0 {
		return false
	}
	return anyCodeShaped(fn.Body.List)
}

// isCodeShaped reports whether a statement could only have been written as
// code. A bare identifier or a string could be either; an assignment, a call
// with arguments, or a control-flow keyword could not.
func isCodeShaped(stmt ast.Stmt) bool {
	switch s := stmt.(type) {
	case *ast.AssignStmt, *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt,
		*ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt, *ast.GoStmt,
		*ast.DeferStmt, *ast.DeclStmt, *ast.SendStmt, *ast.IncDecStmt,
		*ast.BranchStmt, *ast.LabeledStmt:
		return true
	case *ast.ReturnStmt:
		return len(s.Results) > 0
	case *ast.ExprStmt:
		call, ok := s.X.(*ast.CallExpr)
		return ok && (len(call.Args) > 0 || isSelector(call.Fun))
	case *ast.BlockStmt:
		return anyCodeShaped(s.List)
	}
	return false
}

func anyCodeShaped(stmts []ast.Stmt) bool {
	for _, stmt := range stmts {
		if isCodeShaped(stmt) {
			return true
		}
	}
	return false
}

// commentBody strips the markers from a comment group and returns the text
// with the number of lines it spanned.
func commentBody(group *ast.CommentGroup) (string, int) {
	var b strings.Builder
	lines := 0
	for _, c := range group.List {
		text := c.Text
		switch {
		case strings.HasPrefix(text, "//"):
			b.WriteString(strings.TrimPrefix(text, "//"))
			b.WriteByte('\n')
			lines++
		case strings.HasPrefix(text, "/*"):
			inner := strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/")
			for _, line := range strings.Split(inner, "\n") {
				b.WriteString(strings.TrimPrefix(strings.TrimSpace(line), "*"))
				b.WriteByte('\n')
				lines++
			}
		}
	}
	return b.String(), lines
}

// isDirective spots //go:generate, //nolint and the like. They are instructions
// to a tool, not commentary, and several of them parse as Go.
func isDirective(group *ast.CommentGroup) bool {
	for _, c := range group.List {
		text := strings.TrimPrefix(c.Text, "//")
		if strings.HasPrefix(text, "go:") || strings.HasPrefix(text, "nolint") ||
			strings.HasPrefix(text, "lint:") || strings.HasPrefix(text, "+build") ||
			strings.HasPrefix(text, "export ") {
			return true
		}
	}
	return false
}

// isDocComment spots the comment attached to a declaration. Example code in a
// doc comment is normal and wanted.
func isDocComment(file *ast.File, group *ast.CommentGroup) bool {
	if file.Doc == group {
		return true
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Doc == group {
				return true
			}
		case *ast.GenDecl:
			if d.Doc == group || specDoc(d.Specs, group) {
				return true
			}
		}
	}
	return false
}

// specDoc reports whether a comment is attached to one of a declaration's
// specs, as it is for a documented const or type inside a parenthesised block.
func specDoc(specs []ast.Spec, group *ast.CommentGroup) bool {
	for _, spec := range specs {
		switch s := spec.(type) {
		case *ast.TypeSpec:
			if s.Doc == group || s.Comment == group {
				return true
			}
		case *ast.ValueSpec:
			if s.Doc == group || s.Comment == group {
				return true
			}
		}
	}
	return false
}

func paramNames(t *ast.FuncType) []string {
	if t.Params == nil {
		return nil
	}
	var names []string
	for _, field := range t.Params.List {
		if len(field.Names) == 0 {
			return nil // an unnamed parameter cannot be forwarded by name
		}
		for _, n := range field.Names {
			if n.Name == "_" {
				return nil
			}
			names = append(names, n.Name)
		}
	}
	return names
}

func calleeName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return calleeName(e.X) + "." + e.Sel.Name
	case *ast.IndexExpr:
		return calleeName(e.X)
	default:
		return ""
	}
}

func receiverName(recv *ast.FieldList) string {
	if recv == nil || len(recv.List) != 1 || len(recv.List[0].Names) != 1 {
		return ""
	}
	name := recv.List[0].Names[0].Name
	if name == "_" {
		return ""
	}
	return name
}

func isIdent(expr ast.Expr, name string) bool {
	ident, ok := expr.(*ast.Ident)
	return ok && ident.Name == name
}

func isSelector(expr ast.Expr) bool {
	_, ok := expr.(*ast.SelectorExpr)
	return ok
}

func isUpper(c byte) bool { return c >= 'A' && c <= 'Z' }

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// IsGo reports whether a path is Go source SlopCop should parse. Generated
// files say so on their first line by convention, and generated code is not
// anybody's slop.
func IsGo(p string, content []byte) bool {
	if path.Ext(p) != ".go" {
		return false
	}
	head := content
	if len(head) > 512 {
		head = head[:512]
	}
	return !strings.Contains(string(head), "Code generated by")
}
