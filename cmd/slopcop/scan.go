package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/siddarthkay/slopcop/internal/adapters"
	"github.com/siddarthkay/slopcop/internal/config"
	"github.com/siddarthkay/slopcop/internal/diff"
	"github.com/siddarthkay/slopcop/internal/gh"
	"github.com/siddarthkay/slopcop/internal/report"
	"github.com/siddarthkay/slopcop/internal/rules"
	"github.com/siddarthkay/slopcop/internal/runner"
	"github.com/siddarthkay/slopcop/internal/walk"
)

// common are the flags every scanning command shares.
type common struct {
	format     string
	output     string
	root       string
	configPath string
	failOn     string
	workers    int
	limit      int
	noAdapters bool
	noCache    bool
	noBaseline bool
	noGit      bool
	quiet      bool
	verbose    bool
	colour     string
}

func (c *common) bind(fs *flag.FlagSet) {
	fs.StringVar(&c.format, "format", "pretty", "output format: "+strings.Join(report.Formats(), ", "))
	fs.StringVar(&c.output, "output", "", "write the report to this file instead of stdout")
	fs.StringVar(&c.root, "root", "", "repository root")
	fs.StringVar(&c.configPath, "config", "", "config file, overriding the one in the root")
	fs.StringVar(&c.failOn, "fail-on", "", "error, warn, info or never")
	fs.IntVar(&c.workers, "workers", 0, "parallelism (default: one per core)")
	fs.IntVar(&c.limit, "limit", 0, "list at most this many findings")
	fs.BoolVar(&c.noAdapters, "no-adapters", false, "native rules only")
	fs.BoolVar(&c.noCache, "no-cache", false, "ignore and do not write the result cache")
	fs.BoolVar(&c.noBaseline, "no-baseline", false, "judge every finding, baseline included")
	fs.BoolVar(&c.noGit, "no-git", false, "walk the filesystem instead of asking git for the file list")
	fs.BoolVar(&c.quiet, "quiet", false, "print the summary line only")
	fs.BoolVar(&c.verbose, "verbose", false, "say what was skipped and why")
	fs.StringVar(&c.colour, "color", "auto", "colour output: auto, always or never")
	fs.StringVar(&c.colour, "colour", "auto", "alias for --color")
}

// load resolves the config for a root, applying the flags that override it.
func (c *common) load(root string) (*config.Resolved, error) {
	var (
		cfg *config.Resolved
		err error
	)
	if c.configPath != "" {
		data, readErr := os.ReadFile(c.configPath)
		if readErr != nil {
			return nil, readErr
		}
		cfg, err = config.Parse(data, filepath.Base(c.configPath))
	} else {
		cfg, _, err = config.Load(root)
	}
	if err != nil {
		return nil, err
	}

	if c.failOn != "" {
		override := cfg.File
		override.FailOn = c.failOn
		if cfg, err = config.Resolve(override); err != nil {
			return nil, err
		}
	}
	return cfg, nil
}

func (c *common) options(root string, cfg *config.Resolved) runner.Options {
	return runner.Options{
		Root:       root,
		Cfg:        cfg,
		NoCache:    c.noCache,
		NoBaseline: c.noBaseline,
		NoAdapters: c.noAdapters,
		NoGit:      c.noGit,
		Workers:    c.workers,
		Verbose:    c.verbose,
		Log:        func(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) },
	}
}

func (c *common) writer() (io.Writer, func() error, error) {
	if c.output == "" {
		return os.Stdout, func() error { return nil }, nil
	}
	f, err := os.Create(c.output)
	if err != nil {
		return nil, nil, err
	}
	return f, f.Close, nil
}

func (c *common) emit(out *runner.Outcome, extra ...string) (int, error) {
	format := report.Format(c.format)
	if c.quiet {
		format = report.Quiet
	}
	if _, err := report.Parse(string(format)); err != nil {
		return 2, err
	}

	w, done, err := c.writer()
	if err != nil {
		return 2, err
	}
	defer func() {
		if err := done(); err != nil {
			fmt.Fprintf(os.Stderr, "slopcop: could not close %s: %v\n", c.output, err)
		}
	}()

	in := report.Input{
		Findings:  out.Findings,
		Baselined: out.Baselined,
		Scanned:   out.Stats.Files,
		Duration:  runner.Duration(out.Stats.Duration),
		Commit:    out.Commit,
		Failed:    out.Failed,
		Limit:     c.limit,
		Notes:     append(out.Notes, extra...),
		Colour:    colourChoice(c.colour),
	}
	for _, st := range out.Adapters {
		if st.Available && st.Reason == "" {
			in.Linters = append(in.Linters, st.Name)
		}
		if c.verbose {
			in.Notes = append(in.Notes, adapterNote(st))
		}
	}
	if err := report.Write(w, format, in); err != nil {
		return 2, err
	}
	if out.Failed {
		return 1, nil
	}
	return 0, nil
}

func colourChoice(s string) *bool {
	yes, no := true, false
	switch s {
	case "always", "yes", "force":
		return &yes
	case "never", "no", "off":
		return &no
	default:
		return nil
	}
}

func adapterNote(st adapters.Status) string {
	if !st.Available {
		return fmt.Sprintf("%s: skipped (%s)", st.Name, st.Reason)
	}
	return fmt.Sprintf("%s: %d file%s, %d finding%s in %s",
		st.Name, st.Files, plural(st.Files), st.Findings, plural(st.Findings), st.Duration)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func cmdScan(ctx context.Context, args []string) (int, error) {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var c common
	c.bind(fs)
	if err := parseFlags(fs, args); err != nil {
		return 2, err
	}

	target := c.root
	if target == "" {
		target = fs.Arg(0)
	}
	root, err := resolveRoot(target)
	if err != nil {
		return 2, err
	}
	if walk.IsRepo(root) {
		root = walk.Root(root)
	}

	cfg, err := c.load(root)
	if err != nil {
		return 2, err
	}
	if err := warnUnknownRules(cfg); err != nil {
		return 2, err
	}

	out, err := runner.Scan(ctx, c.options(root, cfg))
	if err != nil {
		return 2, err
	}
	return c.emit(out)
}

func cmdDiff(ctx context.Context, args []string) (int, error) {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var c common
	c.bind(fs)
	prFile := fs.String("pr", "", "pull request JSON from GitHub: judge its title and description too")
	if err := parseFlags(fs, args); err != nil {
		return 2, err
	}

	root, err := resolveRoot(c.root)
	if err != nil {
		return 2, err
	}
	if walk.IsRepo(root) {
		root = walk.Root(root)
	}

	base := fs.Arg(0)
	patch, err := readDiff(root, base)
	if err != nil {
		return 2, err
	}
	if len(patch) == 0 && base == "" {
		return 2, fmt.Errorf("empty diff: pass a base ref, or pipe `git diff` in")
	}

	cfg, err := c.load(root)
	if err != nil {
		return 2, err
	}
	if err := warnUnknownRules(cfg); err != nil {
		return 2, err
	}

	o := c.options(root, cfg)
	o.Diff = diff.Parse(patch)
	if *prFile != "" {
		data, err := os.ReadFile(*prFile)
		if err != nil {
			return 2, err
		}
		pr, err := gh.ParsePullRequest(data)
		if err != nil {
			return 2, fmt.Errorf("reading %s: %w", *prFile, err)
		}
		o.PR = pr.Rules(cfg)
	}
	out, err := runner.Review(ctx, o)
	if err != nil {
		return 2, err
	}
	return c.emit(out)
}

// readDiff takes the patch from git when given a base ref, and from stdin when
// not. A pre-push hook pipes; CI passes the merge base.
func readDiff(root, base string) ([]byte, error) {
	if base == "" {
		info, err := os.Stdin.Stat()
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeCharDevice != 0 {
			return nil, fmt.Errorf("nothing on stdin: pass a base ref, or pipe `git diff` in")
		}
		return io.ReadAll(os.Stdin)
	}

	// Three dots: what this branch added since it left the base, not everything
	// that has happened on the base since.
	out, err := exec.Command("git", "-C", root, "diff", "--no-color", base+"...HEAD").Output()
	if err == nil {
		return out, nil
	}
	// A shallow clone has no merge base. Fall back to the plain two-dot diff
	// rather than refusing to run in CI.
	out, err = exec.Command("git", "-C", root, "diff", "--no-color", base).Output()
	if err != nil {
		return nil, fmt.Errorf("could not diff against %s: is it a valid ref?", base)
	}
	return out, nil
}

func warnUnknownRules(cfg *config.Resolved) error {
	unknown := cfg.UnknownRules(rules.All().Has)
	if len(unknown) == 0 {
		return nil
	}
	return fmt.Errorf("config names rules that do not exist: %s\nRun `slopcop rules` for the list",
		strings.Join(unknown, ", "))
}
