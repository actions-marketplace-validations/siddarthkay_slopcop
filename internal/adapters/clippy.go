package adapters

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/siddarthkay/slopcop/internal/finding"
)

//go:embed embed/clippy.toml
var clippyConfig []byte

// Clippy covers Rust. It is the most expensive adapter by a wide margin,
// because getting an answer means compiling the crate, so it is the one most
// likely to be switched off on a large workspace. That is a decision for the
// repository, not for SlopCop: the adapter simply reports how long it took.
type Clippy struct{}

func (*Clippy) Name() string { return "clippy" }
func (*Clippy) Bin() string  { return "cargo" }

func (*Clippy) Owns(paths []string) []string { return filterExt(paths, "rs") }

func (*Clippy) Ready(root string, _ []string) (bool, string) {
	if !exists(root, "Cargo.toml") {
		return false, "no Cargo.toml at the repository root"
	}
	return true, ""
}

// clippyLints are the checks SlopCop turns on. Everything else is allowed, so
// clippy's own defaults do not leak in and make SlopCop look like a Rust style
// guide.
var clippyLints = []string{
	"clippy::cognitive_complexity",
	"clippy::too_many_arguments",
	"clippy::too_many_lines",
	"clippy::needless_return",
	"clippy::needless_bool",
	"clippy::collapsible_if",
	"clippy::collapsible_else_if",
	"clippy::if_same_then_else",
	"clippy::let_and_return",
	"clippy::redundant_closure",
	"clippy::single_match_else",
	"clippy::todo",
	"clippy::unimplemented",
	"clippy::dbg_macro",
	"clippy::print_stdout",
	"clippy::print_stderr",
	"clippy::unwrap_used",
	"clippy::expect_used",
	"clippy::panic",
}

var clippyInterest = Interest{
	"clippy::cognitive_complexity": {ID: "shape/complex-function", Severity: finding.Warn, Message: "Function is too hard to hold in your head. Split it."},
	"clippy::too_many_arguments":   {ID: "structure/too-many-params", Severity: finding.Warn, Message: "Too many parameters. Pass one struct, or split the function."},
	"clippy::too_many_lines":       {ID: "shape/long-function", Severity: finding.Warn, Message: "Function is too long to review in one pass. Split it."},
	"clippy::needless_return":      {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "Explicit return of the last expression. Drop it."},
	"clippy::needless_bool":        {ID: "structure/if-else-returns-boolean", Severity: finding.Warn, Message: "Branching to return a boolean. Return the condition."},
	"clippy::collapsible_if":       {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "Two nested ifs. Combine the conditions."},
	"clippy::collapsible_else_if":  {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "Lone if inside an else. Use else if."},
	"clippy::if_same_then_else":    {ID: "shape/duplicate-block", Severity: finding.Warn, Message: "Two branches with the same body. Combine them."},
	"clippy::let_and_return":       {ID: "structure/not-simplest-form", Severity: finding.Warn, Message: "Bound only to be returned. Return the expression."},
	"clippy::redundant_closure":    {ID: "structure/passthrough-wrapper", Severity: finding.Info, Message: "Closure that only forwards. Pass the function."},
	"clippy::single_match_else":    {ID: "structure/not-simplest-form", Severity: finding.Info, Message: "Match with one real arm. Use if let."},
	"clippy::todo":                 {ID: "artifact/todo-stub", Severity: finding.Error, Message: "todo!() left in. Implement it or delete the path."},
	"clippy::unimplemented":        {ID: "artifact/todo-stub", Severity: finding.Error, Message: "unimplemented!() left in. Implement it or delete the path."},
	"clippy::dbg_macro":            {ID: "code/debug-logging", Severity: finding.Error, Message: "dbg!() left in. Remove it."},
	"clippy::print_stdout":         {ID: "code/debug-logging", Severity: finding.Warn, Message: "println! left in. Remove it or use the logger."},
	"clippy::print_stderr":         {ID: "code/debug-logging", Severity: finding.Warn, Message: "eprintln! left in. Remove it or use the logger."},
	"clippy::unwrap_used":          {ID: "code/panic-as-control-flow", Severity: finding.Info, Message: "unwrap in library code. Return an error."},
	"clippy::expect_used":          {ID: "code/panic-as-control-flow", Severity: finding.Info, Message: "expect in library code. Return an error."},
	"clippy::panic":                {ID: "code/panic-as-control-flow", Severity: finding.Info, Message: "panic in library code. Return an error."},
}

// cargoMessage is one line of cargo's JSON stream.
type cargoMessage struct {
	Reason  string `json:"reason"`
	Message struct {
		Code *struct {
			Code string `json:"code"`
		} `json:"code"`
		Level   string `json:"level"`
		Message string `json:"message"`
		Spans   []struct {
			FileName    string `json:"file_name"`
			LineStart   int    `json:"line_start"`
			LineEnd     int    `json:"line_end"`
			ColumnStart int    `json:"column_start"`
			IsPrimary   bool   `json:"is_primary"`
			Text        []struct {
				Text string `json:"text"`
			} `json:"text"`
		} `json:"spans"`
	} `json:"message"`
}

func (c *Clippy) Execute(ctx context.Context, r Run) ([]finding.Finding, error) {
	confDir, cleanup, err := clippyConfDir()
	if err != nil {
		return nil, err
	}
	defer cleanup()

	out, err := invoke(ctx, invocation{
		Dir: r.Root, Bin: r.Bin, Args: clippyArgs(),
		Env: []string{"CLIPPY_CONF_DIR=" + confDir},
	})
	if err != nil {
		if said := firstCompileError(out); said != "" {
			return nil, fmt.Errorf("the code does not compile here, so nothing was linted: %s", said)
		}
		return nil, err
	}

	wanted := make(map[string]bool, len(r.Paths))
	for _, p := range r.Paths {
		wanted[p] = true
	}

	var found []finding.Finding
	seen := map[string]bool{}
	for _, line := range bytes.Split(out, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var msg cargoMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		if msg.Reason != "compiler-message" || msg.Message.Code == nil {
			continue
		}
		span := primarySpan(msg)
		if span.FileName == "" {
			continue
		}
		path := relative(r.Root, span.FileName)
		if !wanted[path] {
			continue
		}
		snippet := ""
		if len(span.Text) > 0 {
			snippet = strings.TrimSpace(span.Text[0].Text)
		}
		f, ok := emit(clippyInterest, r.Cfg, c.Name(), msg.Message.Code.Code,
			path, span.LineStart, span.ColumnStart, msg.Message.Message, snippet)
		if !ok {
			continue
		}
		// cargo reports the same lint once per target, so a lib+test build
		// duplicates everything.
		key := f.Path + f.RuleID + f.Snippet + string(rune(f.Line))
		if seen[key] {
			continue
		}
		seen[key] = true
		found = append(found, f)
	}
	return found, nil
}

// clippyArgs asks for the lints in clippyLints and nothing else.
//
// Each one is forced. -W is not enough: an allow in the source outranks it, and
// so does -A warnings wherever it sits on the command line, which is how this
// adapter once reported nothing at all. --force-warn outranks both, and it is
// also what brings back the lints clippy has on by default and -A clippy::all
// has just switched off.
func clippyArgs() []string {
	args := []string{
		"clippy", "--message-format=json", "--quiet", "--all-targets", "--",
		// A crate that denies warnings turns any lint into a build failure,
		// and a build that failed is a crate nothing was linted in.
		"--cap-lints", "warn",
		"-A", "clippy::all",
	}
	for _, lint := range clippyLints {
		args = append(args, "--force-warn", lint)
	}
	return args
}

// clippyConfDir puts SlopCop's clippy.toml on disk and returns the directory to
// point CLIPPY_CONF_DIR at.
//
// Cargo lints a crate again whenever that path changes or the file in it is
// touched, so the directory is kept in the user's cache and written only when
// its contents differ. A temporary directory is the fallback where there is no
// cache to keep it in, at the cost of a full lint on every run.
func clippyConfDir() (string, func(), error) {
	if base, err := os.UserCacheDir(); err == nil {
		dir := filepath.Join(base, "slopcop", "clippy")
		if keepFile(dir, "clippy.toml", clippyConfig) == nil {
			return dir, func() {}, nil
		}
	}
	dir, err := os.MkdirTemp("", "slopcop-clippy-*")
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	if err := os.WriteFile(filepath.Join(dir, "clippy.toml"), clippyConfig, 0o644); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return dir, cleanup, nil
}

// keepFile makes a file hold the given content, leaving it alone when it
// already does. The rename is so that two runs starting together cannot leave
// a half-written config for clippy to read.
func keepFile(dir, name string, content []byte) error {
	path := filepath.Join(dir, name)
	if have, err := os.ReadFile(path); err == nil && bytes.Equal(have, content) {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, name+".*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(content)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// firstCompileError finds what rustc said when the build failed. Cargo's own
// stderr only counts the errors.
func firstCompileError(out []byte) string {
	for _, line := range bytes.Split(out, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var msg cargoMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		if msg.Reason != "compiler-message" || msg.Message.Level != "error" {
			continue
		}
		said := msg.Message.Message
		if span := primarySpan(msg); span.FileName != "" {
			said = fmt.Sprintf("%s:%d: %s", span.FileName, span.LineStart, said)
		}
		return clip(said)
	}
	return ""
}

type clippySpan struct {
	FileName    string
	LineStart   int
	ColumnStart int
	Text        []struct {
		Text string `json:"text"`
	}
}

func primarySpan(m cargoMessage) clippySpan {
	for _, s := range m.Message.Spans {
		if s.IsPrimary {
			return clippySpan{s.FileName, s.LineStart, s.ColumnStart, s.Text}
		}
	}
	if len(m.Message.Spans) > 0 {
		s := m.Message.Spans[0]
		return clippySpan{s.FileName, s.LineStart, s.ColumnStart, s.Text}
	}
	return clippySpan{}
}
