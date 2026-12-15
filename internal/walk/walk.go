// Package walk lists the files a scan should read.
//
// In a git repository that means asking git, which already knows what is
// tracked and what .gitignore excludes, and answers in one process for a
// hundred thousand paths. Outside one it means a parallel directory walk that
// prunes the directories nobody wants linted before descending into them.
package walk

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// prunedDirs are never descended into, whatever the config says. They are
// build output and dependency trees: large, generated, and not ours.
var prunedDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "target": true,
	"dist": true, "build": true, "out": true, ".next": true, ".nuxt": true,
	"__pycache__": true, ".venv": true, "venv": true, ".tox": true,
	".mypy_cache": true, ".pytest_cache": true, ".ruff_cache": true,
	".gradle": true, ".idea": true, ".vscode": true, "coverage": true,
	".terraform": true, ".direnv": true, "result": true,
}

// Options control a listing.
type Options struct {
	// Root is the directory to list, relative paths are returned from it.
	Root string
	// NoGit forces the filesystem walk even inside a repository.
	NoGit bool
	// IncludeUntracked lists files git does not track but does not ignore
	// either. On by default: uncommitted slop is still slop.
	IncludeUntracked bool
	// Keep, when set, filters paths. Returning false drops the path before it
	// is ever stat'd, which is where a large repo's time goes.
	Keep func(path string) bool
}

// List returns repository-relative paths, sorted so a run is reproducible.
func List(ctx context.Context, o Options) ([]string, error) {
	if o.Root == "" {
		o.Root = "."
	}
	if !o.NoGit {
		if paths, err := gitList(ctx, o); err == nil {
			return paths, nil
		}
	}
	return fsList(o)
}

// IsRepo reports whether root is inside a git work tree.
func IsRepo(root string) bool {
	cmd := exec.Command("git", "-C", root, "rev-parse", "--is-inside-work-tree")
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

func gitList(ctx context.Context, o Options) ([]string, error) {
	args := []string{"-C", o.Root, "ls-files", "-z", "--cached"}
	if o.IncludeUntracked {
		args = append(args, "--others", "--exclude-standard")
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Stderr = nil
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	fields := bytes.Split(out, []byte{0})
	paths := make([]string, 0, len(fields))
	for _, f := range fields {
		if len(f) == 0 {
			continue
		}
		p := string(f)
		if o.Keep != nil && !o.Keep(p) {
			continue
		}
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths, nil
}

// fsList walks the tree. Directories are handed to a bounded worker pool, so a
// wide tree is read on every core rather than one.
func fsList(o Options) ([]string, error) {
	w := &treeWalker{
		root: filepath.Clean(o.Root),
		keep: o.Keep,
		sem:  make(chan struct{}, runtime.GOMAXPROCS(0)*4),
	}

	w.wg.Add(1)
	w.walk(w.root)
	w.wg.Wait()

	if w.err != nil {
		return nil, w.err
	}
	sort.Strings(w.paths)
	return w.paths, nil
}

// treeWalker is one filesystem walk. The state lives on a struct rather than in
// a closure so that reading a directory and descending into one are separate,
// nameable steps.
type treeWalker struct {
	root string
	keep func(string) bool
	sem  chan struct{}

	mu    sync.Mutex
	wg    sync.WaitGroup
	paths []string
	err   error
}

func (w *treeWalker) walk(dir string) {
	defer w.wg.Done()

	entries, err := os.ReadDir(dir)
	if err != nil {
		// Only a failure to read the root is fatal. A directory that vanished
		// or that we cannot enter is skipped, because a scan should not fail
		// over somebody else's permissions.
		if dir == w.root {
			w.mu.Lock()
			w.err = err
			w.mu.Unlock()
		}
		return
	}

	for _, e := range entries {
		full := filepath.Join(dir, e.Name())
		if e.IsDir() {
			if !prunedDirs[e.Name()] {
				w.descend(full)
			}
			continue
		}
		if !e.Type().IsRegular() && e.Type()&fs.ModeSymlink == 0 {
			continue
		}
		w.record(full)
	}
}

// descend hands a subdirectory to a spare worker when there is one, and reads
// it here when there is not. Blocking on the semaphore instead would deadlock:
// the goroutine holding a slot is waiting for this one.
func (w *treeWalker) descend(dir string) {
	w.wg.Add(1)
	select {
	case w.sem <- struct{}{}:
		go func() {
			defer func() { <-w.sem }()
			w.walk(dir)
		}()
	default:
		w.walk(dir)
	}
}

func (w *treeWalker) record(full string) {
	rel, err := filepath.Rel(w.root, full)
	if err != nil {
		return
	}
	path := filepath.ToSlash(rel)
	if w.keep != nil && !w.keep(path) {
		return
	}
	w.mu.Lock()
	w.paths = append(w.paths, path)
	w.mu.Unlock()
}

// HeadSHA is the commit a scan was taken at, for the report and the baseline.
func HeadSHA(root string) string {
	out, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Root finds the top of the work tree containing dir, falling back to dir.
func Root(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return dir
	}
	return strings.TrimSpace(string(out))
}
