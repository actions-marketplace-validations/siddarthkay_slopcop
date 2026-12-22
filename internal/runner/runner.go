// Package runner is the thing every entry point calls: the CLI, the GitHub
// App, and the tests. It composes the pieces in the order that makes a scan
// fast and its answer honest.
//
// The native engine and the external linters are started together, not one
// after the other. The native pass is bounded by disk and finishes in
// milliseconds; golangci-lint has to compile the module and clippy has to
// compile the crate. Running them in sequence would add the fast one's time to
// the slow one's for no reason. Because they overlap, the native pass cannot
// know yet which files a real parser will answer for, so suppression happens
// afterwards: once the adapters report, any native finding whose rule a
// reporting adapter supersedes is dropped.
package runner

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/siddarthkay/slopcop/internal/adapters"
	"github.com/siddarthkay/slopcop/internal/baseline"
	"github.com/siddarthkay/slopcop/internal/cache"
	"github.com/siddarthkay/slopcop/internal/config"
	"github.com/siddarthkay/slopcop/internal/diff"
	"github.com/siddarthkay/slopcop/internal/engine"
	"github.com/siddarthkay/slopcop/internal/finding"
	"github.com/siddarthkay/slopcop/internal/rules"
	"github.com/siddarthkay/slopcop/internal/source"
	"github.com/siddarthkay/slopcop/internal/version"
	"github.com/siddarthkay/slopcop/internal/walk"
)

// Options configure one run.
type Options struct {
	Root string
	Cfg  *config.Resolved

	// Paths, when set, is scanned instead of walking the repository.
	Paths []string
	// Diff, when set, restricts the run to the added lines of a patch set.
	Diff []diff.File
	// PR, when set, also judges a pull request's title, body and size.
	PR *rules.PR

	NoCache    bool
	NoBaseline bool
	NoAdapters bool
	NoGit      bool
	Workers    int
	Verbose    bool
	Log        func(format string, args ...any)
}

// Outcome is everything a report needs.
type Outcome struct {
	Findings  []finding.Finding
	Baselined []finding.Finding
	Stats     engine.Stats
	Adapters  []adapters.Status
	Notes     []string
	Commit    string
	Failed    bool
	Baseline  *baseline.Set
	Paths     []string
}

func (o *Options) logf(format string, args ...any) {
	if o.Log != nil && o.Verbose {
		o.Log(format, args...)
	}
}

// Scan reads a whole tree.
func Scan(ctx context.Context, o Options) (*Outcome, error) {
	paths := o.Paths
	if len(paths) == 0 {
		listed, err := walk.List(ctx, walk.Options{
			Root:             o.Root,
			NoGit:            o.NoGit,
			IncludeUntracked: true,
			Keep:             func(p string) bool { return !o.Cfg.Ignored(p) },
		})
		if err != nil {
			return nil, fmt.Errorf("listing files: %w", err)
		}
		paths = listed
	}
	o.logf("scanning %d files", len(paths))

	out := &Outcome{Commit: walk.HeadSHA(o.Root), Paths: paths}

	store := cache.Disabled()
	if o.Cfg.Cache && !o.NoCache {
		store = cache.Open(cache.DefaultPath(o.Root), o.salt())
	}

	eng := engine.New(o.Root, o.Cfg)
	eng.Workers = o.Workers
	eng.Cache = store

	var (
		wg      sync.WaitGroup
		native  *engine.Result
		nateErr error
		ext     *adapters.Results
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		native, nateErr = eng.ScanPaths(ctx, paths)
	}()

	if o.Cfg.AdaptersEnabled && !o.NoAdapters {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ext = adapters.RunAll(ctx, adapters.Options{
				Root: o.Root, Paths: paths, Cfg: o.Cfg,
				Verbose: o.Verbose, Log: o.Log,
			})
		}()
	}
	wg.Wait()

	if nateErr != nil {
		return nil, nateErr
	}
	if err := store.Save(); err != nil {
		out.Notes = append(out.Notes, "cache not written: "+err.Error())
	}

	out.Stats = native.Stats
	out.Findings = merge(native.Findings, ext)
	if ext != nil {
		out.Adapters = ext.Statuses
		out.Notes = append(out.Notes, adapterNotes(ext.Errors)...)
	}
	if hits, misses := store.Stats(); hits > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("cache: %d hit, %d miss", hits, misses))
	}

	return o.finish(out)
}

// Review reads only what a patch set added, plus the pull request's own
// metadata. Nothing outside the diff is judged: a contributor is answerable for
// what they wrote, not for what they opened.
func Review(ctx context.Context, o Options) (*Outcome, error) {
	eng := engine.New(o.Root, o.Cfg)
	eng.Workers = o.Workers

	out := &Outcome{Commit: walk.HeadSHA(o.Root)}
	var found []finding.Finding
	var paths []string
	var added []*source.File

	for _, f := range o.Diff {
		if f.Binary || f.Path == "" || o.Cfg.Ignored(f.Path) {
			continue
		}
		paths = append(paths, f.Path)
		entries := diff.AddedLines(f.Patch)
		found = append(found, eng.LintEntries(f.Path, entries)...)
		added = append(added, source.ParseEntries(f.Path, entries))
	}
	found = append(found, eng.LintChange(added)...)
	out.Paths = paths

	if o.PR != nil {
		found = append(found, eng.LintPullRequest(o.PR)...)
	}

	// Adapters read whole files, so their answers are filtered back down to the
	// lines this change added. A pre-existing complex function is not this
	// author's problem; the twenty lines they just added to it are.
	if o.Cfg.AdaptersEnabled && !o.NoAdapters && len(paths) > 0 {
		ext := adapters.RunAll(ctx, adapters.Options{
			Root: o.Root, Paths: paths, Cfg: o.Cfg,
			Verbose: o.Verbose, Log: o.Log,
		})
		out.Adapters = ext.Statuses
		found = merge(found, &adapters.Results{
			Findings: restrictToAdded(ext.Findings, o.Diff),
			Coverage: ext.Coverage,
		})
		out.Notes = append(out.Notes, adapterNotes(ext.Errors)...)
	}

	finding.Sort(found)
	out.Findings = found
	out.Stats = engine.Stats{Files: len(paths)}
	return o.finish(out)
}

// finish applies the baseline and decides the exit status.
func (o *Options) finish(out *Outcome) (*Outcome, error) {
	if !o.NoBaseline && o.Cfg.Baseline != "" {
		set, err := baseline.Load(baselinePath(o.Root, o.Cfg.Baseline))
		if err != nil {
			out.Notes = append(out.Notes, err.Error())
		}
		out.Baseline = set
		out.Findings, out.Baselined = set.Filter(out.Findings)
	}
	out.Failed = o.Cfg.Fails(finding.Tally(out.Findings))
	return out, nil
}

// salt is everything outside a file's own bytes that could change its result.
// A rule change, a config change or a new SlopCop invalidates the cache without
// anybody having to remember to clear it.
func (o *Options) salt() uint64 {
	reg := rules.All()
	ids := reg.IDs()
	parts := append([]string{version.Version}, ids...)
	parts = append(parts, fmt.Sprint(o.Cfg.File))
	return cache.Salt(parts...)
}

// adapterNotes says what the linters could not answer for. A linter that read
// most files and choked on some has not failed, and saying it had would send
// somebody looking for a broken install.
func adapterNotes(errs []error) []string {
	notes := make([]string, 0, len(errs))
	for _, err := range errs {
		prefix := "adapter failed: "
		if errors.As(err, new(*adapters.Unread)) {
			prefix = "adapter incomplete: "
		}
		notes = append(notes, prefix+err.Error())
	}
	return notes
}

// merge drops a native finding when an adapter that read the same file with a
// real parser has already answered its question. Two findings for one problem
// is how a check earns a reputation for noise.
func merge(native []finding.Finding, ext *adapters.Results) []finding.Finding {
	if ext == nil || len(ext.Findings) == 0 {
		return native
	}
	reg := rules.All()
	out := make([]finding.Finding, 0, len(native)+len(ext.Findings))

	for _, f := range native {
		superseded := false
		for _, want := range reg.SupersededBy(f.RuleID) {
			for _, got := range ext.CoveredBy(f.Path) {
				if got == want {
					superseded = true
				}
			}
		}
		if !superseded {
			out = append(out, f)
		}
	}
	out = append(out, ext.Findings...)

	// An adapter and the native engine can still land on the same line with the
	// same rule id, when the rule was not marked as superseded. Keep one.
	seen := make(map[string]struct{}, len(out))
	deduped := out[:0]
	for _, f := range out {
		key := fmt.Sprintf("%s:%d:%s", f.Path, f.Line, f.RuleID)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		deduped = append(deduped, f)
	}
	finding.Sort(deduped)
	return deduped
}

// restrictToAdded keeps the adapter findings that are about this change: the
// ones on a line it added, and, for the few rules a change can trip on a line
// it never touched, the ones anywhere in a file it edited.
func restrictToAdded(found []finding.Finding, files []diff.File) []finding.Finding {
	added := map[string]map[int]bool{}
	for _, f := range files {
		lines := map[int]bool{}
		for _, e := range diff.AddedLines(f.Patch) {
			lines[e.Num] = true
		}
		added[f.Path] = lines
	}
	var out []finding.Finding
	for _, f := range found {
		lines, edited := added[f.Path]
		if !edited {
			continue
		}
		if lines[f.Line] || rules.ScopeOf(f.RuleID) == rules.ScopeFile {
			out = append(out, f)
		}
	}
	return out
}

// baselinePath resolves the configured baseline against the repository root. An
// absolute path is left alone, so a monorepo can keep one baseline outside the
// tree it applies to.
func baselinePath(root, name string) string {
	if name == "" {
		return ""
	}
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(root, name)
}

// Duration renders a scan's wall clock for the report.
func Duration(d time.Duration) string { return d.Round(time.Millisecond).String() }
