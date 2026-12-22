// Package adapters delegates the questions a real parser answers better.
//
// SlopCop's native rules read a line and its neighbours. That is the right tool
// for "is this comment noise" and the wrong one for "is this function too
// complex to review", which needs a syntax tree and, for some languages, a type
// checker. So the structural questions are handed to the linter that already
// does them properly, and SlopCop's job becomes selecting which of that
// linter's opinions are about slop, renaming them into its own vocabulary, and
// suppressing the native guess for any file the linter answered for.
//
// Two rules keep this honest:
//
// An adapter is never required. A missing tool is a skipped adapter and a
// logged line, never a failed run, so a developer's laptop and a CI container
// with the full pinned toolchain both work.
//
// An adapter contributes only the checks SlopCop asked for. Each one runs with
// a configuration SlopCop ships, not the repository's, and only the rule ids in
// its interest list survive. Without that, installing SlopCop would mean
// adopting somebody else's entire style guide.
package adapters

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/siddarthkay/slopcop/internal/config"
	"github.com/siddarthkay/slopcop/internal/finding"
)

// Concern is one external rule SlopCop cares about, restated in its own terms.
type Concern struct {
	// ID is the SlopCop-facing rule id, so `disable` reads the same whether a
	// finding came from a native rule or a linter.
	ID       string
	Severity finding.Severity
	// Message replaces the tool's own wording when it is vague or jargon. Empty
	// keeps whatever the tool said.
	Message string
}

// Interest maps an external rule id to a concern. Anything absent is dropped.
type Interest map[string]Concern

// Run is one adapter invocation.
type Run struct {
	Root  string
	Bin   string
	Paths []string
	Cfg   *config.Resolved
}

// Adapter wraps one external linter.
type Adapter interface {
	// Name is the adapter's id, used in config and in a finding's Source.
	Name() string
	// Bin is the executable to look for.
	Bin() string
	// Owns returns the paths this adapter should be asked about.
	Owns(paths []string) []string
	// Ready reports whether the adapter can run against this repository, given
	// that its binary exists and the paths it owns. A Rust adapter needs a
	// Cargo.toml; an eslint adapter needs somewhere to resolve plugins from.
	Ready(root string, owned []string) (bool, string)
	// Execute runs the tool and returns findings already mapped into SlopCop's
	// vocabulary.
	Execute(ctx context.Context, r Run) ([]finding.Finding, error)
}

// Registered is every adapter SlopCop knows about, in run order.
func Registered() []Adapter {
	return []Adapter{
		&GolangCI{},
		&Ruff{},
		&ESLint{},
		&Clippy{},
		&Semgrep{},
	}
}

// Toolchain resolves executables. A pinned directory wins over PATH, so a nix
// shell or a container image decides which linter version judges the code and
// a developer's stray global install cannot change the verdict.
type Toolchain struct {
	Dir string

	mu       sync.Mutex
	resolved map[string]string
	versions map[string]string
}

// NewToolchain reads SLOPCOP_TOOLCHAIN when no directory is configured.
func NewToolchain(dir string) *Toolchain {
	if dir == "" {
		dir = os.Getenv("SLOPCOP_TOOLCHAIN")
	}
	return &Toolchain{Dir: dir, resolved: map[string]string{}, versions: map[string]string{}}
}

// Look finds an executable, preferring the pinned toolchain.
func (t *Toolchain) Look(bin string) (string, error) {
	t.mu.Lock()
	if path, ok := t.resolved[bin]; ok {
		t.mu.Unlock()
		if path == "" {
			return "", exec.ErrNotFound
		}
		return path, nil
	}
	t.mu.Unlock()

	path := ""
	if t.Dir != "" {
		candidate := filepath.Join(t.Dir, "bin", bin)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			path = candidate
		}
	}
	if path == "" {
		if found, err := exec.LookPath(bin); err == nil {
			path = found
		}
	}

	t.mu.Lock()
	t.resolved[bin] = path
	t.mu.Unlock()

	if path == "" {
		return "", exec.ErrNotFound
	}
	return path, nil
}

// Version runs the tool's version flag once and caches the answer.
func (t *Toolchain) Version(bin, path string, args ...string) string {
	t.mu.Lock()
	if v, ok := t.versions[bin]; ok {
		t.mu.Unlock()
		return v
	}
	t.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, args...).CombinedOutput()
	v := "unknown"
	if err == nil {
		if line, _, _ := strings.Cut(string(out), "\n"); line != "" {
			v = strings.TrimSpace(line)
		}
	}

	t.mu.Lock()
	t.versions[bin] = v
	t.mu.Unlock()
	return v
}

// Status is what `slopcop doctor` prints about one adapter.
type Status struct {
	Name      string `json:"name"`
	Bin       string `json:"bin"`
	Path      string `json:"path,omitempty"`
	Version   string `json:"version,omitempty"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	Files     int    `json:"files"`
	Findings  int    `json:"findings"`
	Duration  string `json:"duration,omitempty"`
}

// Results is everything the adapter layer produced.
type Results struct {
	Findings []finding.Finding
	Statuses []Status
	// Coverage maps a path to the adapters that reported on it, which is how
	// the engine knows to drop its own guess.
	Coverage map[string][]string
	Errors   []error
}

// CoveredBy is the lookup the engine uses.
func (r *Results) CoveredBy(path string) []string {
	if r == nil {
		return nil
	}
	return r.Coverage[path]
}

// Options configure a run of the whole adapter layer.
type Options struct {
	Root      string
	Paths     []string
	Cfg       *config.Resolved
	Toolchain *Toolchain
	// Verbose reports skipped adapters and tool stderr.
	Verbose bool
	Log     func(format string, args ...any)
}

// RunAll runs every enabled adapter concurrently and merges the results.
// Adapters are independent processes over disjoint file sets, so there is
// nothing to serialise: the wall clock is the slowest single linter, not their
// sum.
func RunAll(ctx context.Context, o Options) *Results {
	res := &Results{Coverage: map[string][]string{}}
	if o.Cfg == nil || !o.Cfg.AdaptersEnabled {
		return res
	}
	if o.Toolchain == nil {
		o.Toolchain = NewToolchain(o.Cfg.Toolchain)
	}
	logf := o.Log
	if logf == nil {
		logf = func(string, ...any) {}
	}

	type outcome struct {
		status   Status
		findings []finding.Finding
		paths    []string
		err      error
	}

	all := Registered()
	outcomes := make([]outcome, len(all))
	var wg sync.WaitGroup

	for i, a := range all {
		st := Status{Name: a.Name(), Bin: a.Bin()}

		if !o.Cfg.AdapterEnabled(a.Name()) {
			st.Reason = "disabled in config"
			outcomes[i] = outcome{status: st}
			continue
		}
		owned := a.Owns(o.Paths)
		if len(owned) == 0 {
			st.Reason = "no files of this language"
			outcomes[i] = outcome{status: st}
			continue
		}
		st.Files = len(owned)

		path, err := o.Toolchain.Look(a.Bin())
		if err != nil {
			st.Reason = fmt.Sprintf("%s not found on PATH or in the pinned toolchain", a.Bin())
			outcomes[i] = outcome{status: st}
			logf("adapter %s skipped: %s", a.Name(), st.Reason)
			continue
		}
		st.Path = path

		if ok, why := a.Ready(o.Root, owned); !ok {
			st.Reason = why
			outcomes[i] = outcome{status: st}
			logf("adapter %s skipped: %s", a.Name(), why)
			continue
		}
		st.Available = true

		wg.Add(1)
		go func(i int, a Adapter, st Status, owned []string, bin string) {
			defer wg.Done()
			start := time.Now()
			runCtx, cancel := context.WithTimeout(ctx, o.Cfg.AdapterTimeout)
			defer cancel()

			found, err := a.Execute(runCtx, Run{Root: o.Root, Bin: bin, Paths: owned, Cfg: o.Cfg})
			st.Duration = time.Since(start).Round(time.Millisecond).String()
			st.Findings = len(found)
			if err != nil && !errors.As(err, new(*Unread)) {
				st.Reason = err.Error()
			}
			outcomes[i] = outcome{status: st, findings: found, paths: owned, err: err}
		}(i, a, st, owned, path)
	}
	wg.Wait()

	for _, oc := range outcomes {
		if oc.status.Name == "" {
			continue
		}
		res.Statuses = append(res.Statuses, oc.status)
		var unread *Unread
		if oc.err != nil {
			res.Errors = append(res.Errors, fmt.Errorf("%s: %w", oc.status.Name, oc.err))
			// A tool that failed answered nothing, so its files stay uncovered
			// and the native rules keep their say.
			if !errors.As(oc.err, &unread) {
				continue
			}
		}
		for _, p := range oc.paths {
			if unread != nil {
				if _, skipped := unread.Files[p]; skipped {
					continue
				}
			}
			res.Coverage[p] = append(res.Coverage[p], oc.status.Name)
		}
		res.Findings = append(res.Findings, oc.findings...)
	}
	finding.Sort(res.Findings)
	return res
}

// Probe reports what is installed without running anything, for doctor.
func Probe(root string, paths []string, cfg *config.Resolved, tc *Toolchain) []Status {
	if tc == nil {
		tc = NewToolchain(cfg.Toolchain)
	}
	var out []Status
	for _, a := range Registered() {
		st := Status{Name: a.Name(), Bin: a.Bin()}
		switch {
		case !cfg.AdapterEnabled(a.Name()):
			st.Reason = "disabled in config"
		default:
			path, err := tc.Look(a.Bin())
			if err != nil {
				st.Reason = "not installed"
				break
			}
			st.Path = path
			st.Version = tc.Version(a.Bin(), path, versionArgs(a.Bin())...)
			if ok, why := a.Ready(root, a.Owns(paths)); !ok {
				st.Reason = why
				break
			}
			st.Available = true
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func versionArgs(bin string) []string {
	switch bin {
	case "cargo":
		return []string{"clippy", "--version"}
	case "eslint":
		return []string{"--version"}
	default:
		return []string{"--version"}
	}
}

// filterExt is the shared "which of these paths are mine" helper.
func filterExt(paths []string, exts ...string) []string {
	want := make(map[string]bool, len(exts))
	for _, e := range exts {
		want[e] = true
	}
	var out []string
	for _, p := range paths {
		ext := strings.ToLower(filepath.Ext(p))
		if want[strings.TrimPrefix(ext, ".")] {
			out = append(out, p)
		}
	}
	return out
}

// exists reports whether a path is present under root.
func exists(root string, names ...string) bool {
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(root, n)); err == nil {
			return true
		}
	}
	return false
}

// writeTemp puts an embedded config on disk for a tool that will only read one
// from a file. The file is removed by the caller's cleanup.
func writeTemp(pattern string, content []byte) (string, func(), error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", func() {}, err
	}
	if _, err := f.Write(content); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", func() {}, err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", func() {}, err
	}
	return f.Name(), func() { os.Remove(f.Name()) }, nil
}

// invocation is one run of a linter.
type invocation struct {
	Dir  string
	Bin  string
	Args []string
	// Env is added to the inherited environment.
	Env []string
	// FindingsExit is the status this tool exits with to say that it ran and
	// found something. Zero for a tool that has no such status.
	FindingsExit int
}

// exitError is a tool that ran to the end and reported that it had failed.
type exitError struct {
	Code   int
	Stderr string
}

func (e *exitError) Error() string {
	if e.Stderr == "" {
		return fmt.Sprintf("exit status %d", e.Code)
	}
	return fmt.Sprintf("exit status %d: %s", e.Code, e.Stderr)
}

// invoke runs a linter and returns its stdout. Any exit status other than
// zero and the one the tool keeps for "found something" is a failure, however
// much it printed first: several linters write a complete-looking JSON report
// and only then say, through the status, that part of the run was lost. Stdout
// comes back with an exitError so the caller can quote what the report says
// went wrong.
func invoke(ctx context.Context, inv invocation) ([]byte, error) {
	cmd := exec.CommandContext(ctx, inv.Bin, inv.Args...)
	cmd.Dir = inv.Dir
	cmd.Env = append(withoutTokens(os.Environ()), inv.Env...)
	var stderr strings.Builder
	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("timed out after %s", ctx.Err())
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() < 0 {
		return nil, err
	}
	if inv.FindingsExit != 0 && exit.ExitCode() == inv.FindingsExit {
		return out, nil
	}
	return out, &exitError{Code: exit.ExitCode(), Stderr: clip(strings.TrimSpace(stderr.String()))}
}

// explain attaches what a tool's report says went wrong to a failed run whose
// stderr said nothing, which is where semgrep and cargo both leave it.
func explain(err error, said string) error {
	var failed *exitError
	if said == "" || !errors.As(err, &failed) || failed.Stderr != "" {
		return err
	}
	return &exitError{Code: failed.Code, Stderr: clip(strings.TrimSpace(said))}
}

func clip(msg string) string {
	if len(msg) > 400 {
		return msg[:400] + "…"
	}
	return msg
}

// Unread is the error an adapter returns alongside its findings when the tool
// answered for most files and could not read some of them. The findings stand.
// The files it names stay uncovered, so the native rules keep their say there.
type Unread struct {
	// Files maps a path to what the tool said about it.
	Files map[string]string
}

func (u *Unread) Error() string {
	paths := make([]string, 0, len(u.Files))
	for p := range u.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	msg := fmt.Sprintf("could not read %s: %s", paths[0], firstLine(u.Files[paths[0]]))
	switch more := len(paths) - 1; {
	case more == 1:
		msg += " (and 1 more file)"
	case more > 1:
		msg += fmt.Sprintf(" (and %d more files)", more)
	}
	return msg
}

// add records a file the tool could not read, keeping the first reason given.
func (u *Unread) add(path, why string) {
	if u.Files == nil {
		u.Files = map[string]string{}
	}
	if _, seen := u.Files[path]; !seen {
		u.Files[path] = why
	}
}

// orNil is the error to return: nothing when every file was read.
func (u *Unread) orNil() error {
	if len(u.Files) == 0 {
		return nil
	}
	return u
}

// withoutTokens keeps GitHub credentials away from the linters. None needs one,
// and a repository's own eslint config is code this repository did not write.
func withoutTokens(env []string) []string {
	kept := make([]string, 0, len(env))
	for _, entry := range env {
		switch name, _, _ := strings.Cut(entry, "="); name {
		case "GITHUB_TOKEN", "GH_TOKEN", "SLOPCOP_GITHUB_TOKEN":
		default:
			kept = append(kept, entry)
		}
	}
	return kept
}

// decodeFirstJSON reads one JSON document out of a tool's stdout and ignores
// whatever it printed afterwards. golangci-lint follows its JSON report with a
// human-readable tally, and a plain Unmarshal chokes on it.
func decodeFirstJSON(data []byte, out any) error {
	trimmed := trimToJSON(data)
	if len(trimmed) == 0 {
		return fmt.Errorf("no JSON in the tool's output")
	}
	return json.NewDecoder(bytes.NewReader(trimmed)).Decode(out)
}

// relative rewrites an absolute path from a tool back to repository-relative,
// so a finding lines up with the baseline, the cache and the diff.
func relative(root, path string) string {
	if !filepath.IsAbs(path) {
		return filepath.ToSlash(path)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return filepath.ToSlash(path)
	}
	if rel, ok := inside(abs, path); ok {
		return rel
	}
	// A linter reports where a file really is. When the root was reached
	// through a symlink, as /tmp is on macOS, that is a different path, and
	// measured from the root as given it leads out of the repository.
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		if rel, ok := inside(resolved, path); ok {
			return rel
		}
	}
	rel, err := filepath.Rel(abs, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

// inside gives a path relative to a directory, when it is under it.
func inside(dir, path string) (string, bool) {
	rel, err := filepath.Rel(dir, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// emit builds a finding from an interest entry, or reports that the rule is one
// SlopCop did not ask about.
func emit(in Interest, cfg *config.Resolved, source, extID, path string, line, col int, msg, snippet string) (finding.Finding, bool) {
	c, ok := in[extID]
	if !ok {
		return finding.Finding{}, false
	}
	if c.Message != "" {
		msg = c.Message
	}
	sev := cfg.AdapterSeverity(c.ID, c.Severity)
	if sev == finding.Off || !cfg.Enabled(path, c.ID) {
		return finding.Finding{}, false
	}
	return finding.Finding{
		RuleID:   c.ID,
		Severity: cfg.Severity(path, c.ID, sev),
		Message:  strings.TrimSpace(msg),
		Path:     path,
		Line:     line,
		Col:      col,
		Snippet:  snippet,
		Source:   source,
	}, true
}
