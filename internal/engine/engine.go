// Package engine runs the native rules over files, in parallel.
//
// The shape of the hot loop is the whole performance story. For each line the
// engine lowercases it once into a reused buffer, runs the Aho-Corasick
// prefilter once, and then runs only the handful of regexes whose literals were
// present. Config is consulted once per file, never per line, because a glob
// match costs more than a rule does. Nothing in the loop allocates.
package engine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/siddarthkay/slopcop/internal/cache"
	"github.com/siddarthkay/slopcop/internal/config"
	"github.com/siddarthkay/slopcop/internal/finding"
	"github.com/siddarthkay/slopcop/internal/goast"
	"github.com/siddarthkay/slopcop/internal/prefilter"
	"github.com/siddarthkay/slopcop/internal/rules"
	"github.com/siddarthkay/slopcop/internal/source"
)

// Engine lints files with the native rule set.
type Engine struct {
	root string
	cfg  *config.Resolved
	reg  *rules.Registry

	// Covered reports which adapters have already answered for a path, so a
	// native rule that a real parser supersedes is dropped rather than
	// duplicated. Nil means no adapter ran.
	Covered func(path string) []string

	// Workers is the parallelism. Zero means one per core.
	Workers int

	// Cache, when set, skips files whose contents have been linted before.
	// It is keyed on content, so a fresh CI checkout still hits.
	Cache *cache.Cache
}

// New builds an engine rooted at a directory.
func New(root string, cfg *config.Resolved) *Engine {
	return &Engine{root: root, cfg: cfg, reg: rules.All()}
}

// Registry exposes the compiled rules, for `slopcop rules` and doctor.
func (e *Engine) Registry() *rules.Registry { return e.reg }

// Stats describe what a scan touched.
type Stats struct {
	Files    int           `json:"files"`
	Bytes    int64         `json:"bytes"`
	Lines    int64         `json:"lines"`
	Skipped  int           `json:"skipped"`
	Duration time.Duration `json:"-"`
}

// Result is a scan's output.
type Result struct {
	Findings []finding.Finding `json:"findings"`
	Stats    Stats             `json:"stats"`
}

// ScanPaths lints every path, reading them on a pool of workers. Paths are
// relative to the engine root.
func (e *Engine) ScanPaths(ctx context.Context, paths []string) (*Result, error) {
	start := time.Now()
	workers := e.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers > len(paths) {
		workers = max(1, len(paths))
	}

	var (
		jobs    = make(chan string, workers*8)
		perWkr  = make([][]finding.Finding, workers)
		wg      sync.WaitGroup
		files   atomic.Int64
		bytesN  atomic.Int64
		linesN  atomic.Int64
		skipped atomic.Int64
		scanErr atomic.Pointer[error]
	)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			st := newWorker(e)
			for path := range jobs {
				found, read, err := st.scanOne(path)
				if err != nil {
					skipped.Add(1)
					recordScanError(&scanErr, err)
					continue
				}
				perWkr[w] = append(perWkr[w], found...)
				files.Add(1)
				bytesN.Add(read.bytes)
				linesN.Add(read.lines)
			}
		}(w)
	}

	for _, p := range paths {
		select {
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return nil, ctx.Err()
		case jobs <- p:
		}
	}
	close(jobs)
	wg.Wait()

	if p := scanErr.Load(); p != nil {
		return nil, *p
	}

	return &Result{
		Findings: gather(perWkr),
		Stats: Stats{
			Files:    int(files.Load()),
			Bytes:    bytesN.Load(),
			Lines:    linesN.Load(),
			Skipped:  int(skipped.Load()),
			Duration: time.Since(start),
		},
	}, nil
}

// gather flattens the per-worker slices. Each worker appends to its own, so the
// hot loop never touches a shared structure and there is no lock to contend on;
// the cost is this one pass at the end.
func gather(parts [][]finding.Finding) []finding.Finding {
	total := 0
	for _, part := range parts {
		total += len(part)
	}
	all := make([]finding.Finding, 0, total)
	for _, part := range parts {
		all = append(all, part...)
	}
	finding.Sort(all)
	return all
}

// MemFile is a file that is already in memory, as when a repository has been
// downloaded as one tarball rather than read from disk.
type MemFile struct {
	Path    string
	Content []byte
}

// ScanFiles lints in-memory files on the same worker pool as a disk scan. The
// GitHub App uses it: one tarball request for a whole repository beats one blob
// request per file by three orders of magnitude.
func (e *Engine) ScanFiles(ctx context.Context, files []MemFile) (*Result, error) {
	start := time.Now()
	workers := e.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers > len(files) {
		workers = max(1, len(files))
	}

	var (
		jobs   = make(chan MemFile, workers*8)
		perWkr = make([][]finding.Finding, workers)
		wg     sync.WaitGroup
		linesN atomic.Int64
		bytesN atomic.Int64
		count  atomic.Int64
	)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			st := newWorker(e)
			for file := range jobs {
				if IsBinary(file.Content) {
					continue
				}
				found, lines := st.lint(file.Path, file.Content)
				perWkr[w] = append(perWkr[w], found...)
				linesN.Add(int64(lines))
				bytesN.Add(int64(len(file.Content)))
				count.Add(1)
			}
		}(w)
	}

	for _, f := range files {
		select {
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return nil, ctx.Err()
		case jobs <- f:
		}
	}
	close(jobs)
	wg.Wait()

	return &Result{Findings: gather(perWkr), Stats: Stats{
		Files: int(count.Load()), Bytes: bytesN.Load(), Lines: linesN.Load(),
		Duration: time.Since(start),
	}}, nil
}

// read is what one file cost, for the run summary.
type readStats struct {
	bytes int64
	lines int64
}

// scanOne reads a file and lints it, or returns its cached result. The cache is
// keyed on content, so a fresh checkout in CI still hits.
func (w *worker) scanOne(path string) ([]finding.Finding, readStats, error) {
	content, err := w.e.read(path)
	if err != nil {
		return nil, readStats{}, err
	}

	stats := readStats{bytes: int64(len(content))}
	key := w.e.Cache.KeyFor(path, content)
	if found, ok := w.e.Cache.Get(key); ok {
		return found, stats, nil
	}

	found, lines := w.lint(path, content)
	w.e.Cache.Put(key, found)
	stats.lines = int64(lines)
	return found, stats, nil
}

// LintSource lints content already in memory, as a whole file.
func (e *Engine) LintSource(path string, content []byte) []finding.Finding {
	found, _ := newWorker(e).lint(path, content)
	return found
}

// LintEntries lints a set of numbered lines, as produced by a diff. File-shape
// rules that need the whole file are skipped: a hunk cannot answer them.
func (e *Engine) LintEntries(path string, entries []source.Entry) []finding.Finding {
	w := newWorker(e)
	f := source.ParseEntries(path, entries)
	return w.lintFile(f)
}

var errSkip = errors.New("skipped")

// recordScanError keeps the first real failure. A skipped file is not one: a
// binary, an oversized blob or a broken symlink is expected and reported as a
// count rather than as an error.
func recordScanError(slot *atomic.Pointer[error], err error) {
	if errors.Is(err, errSkip) {
		return
	}
	slot.CompareAndSwap(nil, &err)
}

// read loads a file, refusing the ones no rule should see: too large, binary,
// or unreadable for a reason that is about the filesystem rather than the code.
func (e *Engine) read(path string) ([]byte, error) {
	full := filepath.Join(e.root, path)
	info, err := os.Lstat(full)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errSkip
	}
	if e.cfg.MaxFileBytes > 0 && info.Size() > int64(e.cfg.MaxFileBytes) {
		return nil, errSkip
	}

	f, err := os.Open(full)
	if err != nil {
		if os.IsNotExist(err) || os.IsPermission(err) {
			return nil, errSkip
		}
		return nil, err
	}
	defer f.Close()

	content, err := io.ReadAll(f)
	if err != nil {
		return nil, errSkip
	}
	if IsBinary(content) {
		return nil, errSkip
	}
	return content, nil
}

// IsBinary decides from the first block. A NUL byte in text is a file that was
// never meant to be read as text, whatever its extension claims.
func IsBinary(content []byte) bool {
	head := content
	if len(head) > 8192 {
		head = head[:8192]
	}
	return bytes.IndexByte(head, 0) >= 0
}

// worker holds the per-goroutine scratch. One of these lives for a whole scan,
// so the buffers are allocated once and the hot loop allocates nothing.
type worker struct {
	e     *Engine
	set   *prefilter.Set
	lower []byte
	// enabled is indexed by rule index and rebuilt once per file.
	enabled []bool
	fileOn  []bool
}

func newWorker(e *Engine) *worker {
	return &worker{
		e:       e,
		set:     e.reg.Matcher().NewSet(),
		lower:   make([]byte, 0, 256),
		enabled: make([]bool, len(e.reg.Line)),
		fileOn:  make([]bool, len(e.reg.File)),
	}
}

// lint reads a whole file. Parse marks it as whole, which is what the shape
// rules check before they answer.
func (w *worker) lint(path string, content []byte) ([]finding.Finding, int) {
	f := source.Parse(path, content)
	out := w.lintFile(f)
	out = append(out, w.goAnalysis(path, content)...)
	return out, len(f.Lines)
}

// goAnalysis is the one language SlopCop reads with a real parser without
// asking for anything to be installed, because that parser is in its own
// standard library.
func (w *worker) goAnalysis(path string, content []byte) []finding.Finding {
	if !goast.IsGo(path, content) || w.e.cfg.Ignored(path) {
		return nil
	}
	var out []finding.Finding
	for _, f := range goast.Analyze(path, content) {
		if !w.e.cfg.Enabled(path, f.RuleID) {
			continue
		}
		f.Severity = w.e.cfg.Severity(path, f.RuleID, f.Severity)
		out = append(out, f)
	}
	return out
}

// prepare decides, once per file, which rules may run. Everything the decision
// depends on — config globs, language, adapter coverage — is fixed for the
// whole file, so asking again per line would be pure waste.
func (w *worker) prepare(f *source.File) {
	covered := map[string]bool{}
	if w.e.Covered != nil {
		for _, name := range w.e.Covered(f.Path) {
			covered[name] = true
		}
	}
	supersededBy := func(list []string) bool {
		for _, name := range list {
			if covered[name] {
				return true
			}
		}
		return false
	}

	for i, rule := range w.e.reg.Line {
		w.enabled[i] = rule.Applies(f.Lang) &&
			!supersededBy(rule.SupersededBy) &&
			w.e.cfg.Enabled(f.Path, rule.ID)
	}
	for i, rule := range w.e.reg.File {
		w.fileOn[i] = (!rule.WholeOnly || f.Whole) &&
			!supersededBy(rule.SupersededBy) &&
			w.e.cfg.Enabled(f.Path, rule.ID)
	}
}

func (w *worker) lintFile(f *source.File) []finding.Finding {
	if w.e.cfg.Ignored(f.Path) {
		return nil
	}
	w.prepare(f)

	var out []finding.Finding
	ctx := &rules.Ctx{File: f}
	reg := w.e.reg
	always := reg.Always()

	for i := range f.Lines {
		line := f.Lines[i]
		if line.Kind == source.KindBlank || len(line.Raw) == 0 {
			continue
		}
		ctx.Idx = i

		w.set.Reset()
		w.lower = prefilter.ToLowerASCII(w.lower, line.Raw)
		reg.Matcher().Match(w.lower, w.set)

		for _, id := range w.set.IDs {
			out = w.apply(out, ctx, id, line)
		}
		for _, id := range always {
			out = w.apply(out, ctx, id, line)
		}
	}

	for i, rule := range reg.File {
		if !w.fileOn[i] {
			continue
		}
		at := rule.Fn(f)
		if at == 0 {
			continue
		}
		out = append(out, w.finding(f, rule.ID, rule.Severity, rule.Message, at, snippetAt(f, at)))
	}
	return out
}

func (w *worker) apply(out []finding.Finding, ctx *rules.Ctx, id int32, line source.Line) []finding.Finding {
	if int(id) >= len(w.enabled) || !w.enabled[id] {
		return out
	}
	rule := w.e.reg.Rule(id)
	text := rule.TextFor(line)
	if len(text) == 0 {
		return out
	}
	ctx.Text = text
	if !rule.Match(ctx) {
		return out
	}
	return append(out, w.finding(ctx.File, rule.ID, rule.Severity, rule.Message, line.Num, line.Raw))
}

func (w *worker) finding(f *source.File, id string, sev finding.Severity, msg string, line int, raw []byte) finding.Finding {
	return finding.Finding{
		RuleID:   id,
		Severity: w.e.cfg.Severity(f.Path, id, sev),
		Message:  msg,
		Path:     f.Path,
		Line:     line,
		Snippet:  snippet(raw),
		Source:   "slopcop",
	}
}

const snippetMax = 160

func snippet(raw []byte) string {
	t := bytes.TrimSpace(raw)
	if len(t) > snippetMax {
		t = t[:snippetMax]
	}
	return string(t)
}

func snippetAt(f *source.File, line int) []byte {
	for _, l := range f.Lines {
		if l.Num == line {
			return l.Raw
		}
	}
	return nil
}

// LintText runs the prose rules over a free-text blob: a pull request body, a
// commit message, a release note.
func (e *Engine) LintText(text, label string) []finding.Finding {
	f := source.Parse(label+".md", []byte(text))
	f.Path = label
	w := newWorker(e)
	return w.lintFile(f)
}

// LintChange runs the rules that need to see every file a change touched.
func (e *Engine) LintChange(files []*source.File) []finding.Finding {
	w := newWorker(e)
	var out []finding.Finding
	for _, rule := range e.reg.Change {
		judged := make([]*source.File, 0, len(files))
		for _, f := range files {
			if !e.cfg.Ignored(f.Path) && e.cfg.Enabled(f.Path, rule.ID) {
				judged = append(judged, f)
			}
		}
		for _, hit := range rule.Fn(judged) {
			msg := hit.Message
			if msg == "" {
				msg = rule.Message
			}
			out = append(out, w.finding(hit.File, rule.ID, rule.Severity, msg, hit.Line, snippetAt(hit.File, hit.Line)))
		}
	}
	return out
}

// LintPullRequest runs the pull request rules over its metadata.
func (e *Engine) LintPullRequest(pr *rules.PR) []finding.Finding {
	if pr.MaxAdded == 0 {
		pr.MaxAdded = e.cfg.MaxAddedLines
	}
	if pr.MaxFiles == 0 {
		pr.MaxFiles = e.cfg.MaxChangedFiles
	}
	var out []finding.Finding
	for _, rule := range e.reg.PR {
		if !e.cfg.Enabled(finding.PullRequest, rule.ID) || !rule.Match(pr) {
			continue
		}
		out = append(out, finding.Finding{
			RuleID:   rule.ID,
			Severity: e.cfg.Severity(finding.PullRequest, rule.ID, rule.Severity),
			Message:  rule.Message,
			Path:     finding.PullRequest,
			Snippet:  snippet([]byte(pr.Title)),
			Source:   "slopcop",
		})
	}
	out = append(out, e.LintText(pr.Body, finding.PullRequest)...)
	return out
}
