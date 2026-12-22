package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/siddarthkay/slopcop/internal/adapters"
	"github.com/siddarthkay/slopcop/internal/baseline"
	"github.com/siddarthkay/slopcop/internal/config"
	"github.com/siddarthkay/slopcop/internal/finding"
	"github.com/siddarthkay/slopcop/internal/rules"
	"github.com/siddarthkay/slopcop/internal/runner"
	"github.com/siddarthkay/slopcop/internal/version"
	"github.com/siddarthkay/slopcop/internal/walk"
)

func cmdRules(args []string) (int, error) {
	fs := flag.NewFlagSet("rules", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	scope := fs.String("scope", "", "only rules whose id starts with this")
	if err := parseFlags(fs, args); err != nil {
		return 2, err
	}

	docs := rules.All().Docs()
	if prefix := *scope; prefix != "" {
		var kept []rules.Doc
		for _, d := range docs {
			if strings.HasPrefix(d.ID, prefix) {
				kept = append(kept, d)
			}
		}
		docs = kept
	}
	if arg := fs.Arg(0); arg != "" {
		var kept []rules.Doc
		for _, d := range docs {
			if strings.Contains(d.ID, arg) {
				kept = append(kept, d)
			}
		}
		docs = kept
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return 0, enc.Encode(docs)
	}

	width := 0
	for _, d := range docs {
		if len(d.ID) > width {
			width = len(d.ID)
		}
	}
	byScope := map[string]int{}
	for _, d := range docs {
		byScope[strings.SplitN(d.ID, "/", 2)[0]]++
		fmt.Printf("%-5s  %-*s  %s\n", d.Severity, width, d.ID, d.Message)
	}

	scopes := make([]string, 0, len(byScope))
	for s := range byScope {
		scopes = append(scopes, s)
	}
	sort.Strings(scopes)
	parts := make([]string, 0, len(scopes))
	for _, s := range scopes {
		parts = append(parts, fmt.Sprintf("%s %d", s, byScope[s]))
	}
	fmt.Printf("\n%d rules: %s\n", len(docs), strings.Join(parts, ", "))
	return 0, nil
}

func cmdExplain(args []string) (int, error) {
	if len(args) == 0 {
		return 2, fmt.Errorf("explain needs a rule id; `slopcop rules` lists them")
	}
	id := args[0]
	reg := rules.All()

	for _, rule := range reg.Line {
		if rule.ID != id {
			continue
		}
		fmt.Printf("%s  [%s]\n\n%s\n", rule.ID, rule.Severity, rule.Message)
		if len(rule.SupersededBy) > 0 {
			fmt.Printf("\nSuperseded by %s when one of them has read the file.\n",
				strings.Join(rule.SupersededBy, ", "))
		}
		printExamples("Fires on", rule.Hits)
		printExamples("Does not fire on", rule.Misses)
		if len(rule.Lits) > 0 {
			fmt.Printf("\nPrefiltered on: %s\n", strings.Join(rule.Lits, ", "))
		}
		fmt.Printf("\nTurn it off with:\n\n  disable:\n    - %s\n", rule.ID)
		return 0, nil
	}
	for _, rule := range reg.File {
		if rule.ID == id {
			fmt.Printf("%s  [%s]\n\n%s\n\nReads the whole file.\n", rule.ID, rule.Severity, rule.Message)
			return 0, nil
		}
	}
	for _, rule := range reg.PR {
		if rule.ID == id {
			fmt.Printf("%s  [%s]\n\n%s\n\nReads the pull request, not the code.\n",
				rule.ID, rule.Severity, rule.Message)
			return 0, nil
		}
	}
	for _, rule := range rules.External() {
		if rule.ID == id {
			fmt.Printf("%s  [%s]\n\n%s\n\nReported by: %s.\n",
				rule.ID, rule.Severity, rule.Message, strings.Join(rule.Sources, ", "))
			return 0, nil
		}
	}
	return 2, fmt.Errorf("no rule called %q; `slopcop rules` lists them", id)
}

func printExamples(heading string, examples []string) {
	if len(examples) == 0 {
		return
	}
	fmt.Printf("\n%s:\n", heading)
	for _, e := range examples {
		for _, line := range strings.Split(e, "\n") {
			fmt.Printf("    %s\n", line)
		}
	}
}

func cmdBaseline(ctx context.Context, args []string) (int, error) {
	fs := flag.NewFlagSet("baseline", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var c common
	c.bind(fs)
	prune := fs.Bool("prune", false, "keep only the entries that still match something")
	if err := parseFlags(fs, args); err != nil {
		return 2, err
	}

	root, err := resolveRoot(firstNonEmpty(c.root, fs.Arg(0)))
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

	o := c.options(root, cfg)
	o.NoBaseline = true // a baseline is written from everything, not from what a previous one let through
	out, err := runner.Scan(ctx, o)
	if err != nil {
		return 2, err
	}

	findings := out.Findings
	if *prune {
		// Rewriting from a fresh scan already drops whatever no longer matches.
		// The flag exists so that intent is visible in the shell history.
		fmt.Fprintln(os.Stderr, "pruning: entries that no longer match anything are dropped")
	}

	path := cfg.Baseline
	if !strings.HasPrefix(path, "/") {
		path = root + "/" + path
	}
	written, err := baseline.Write(path, out.Commit, findings)
	if err != nil {
		return 2, err
	}

	c2 := finding.Tally(findings)
	fmt.Printf("Baselined %d finding%s (%d error%s, %d warning%s) from %d file%s into %s\n",
		len(written.Entries), plural(len(written.Entries)),
		c2.Error, plural(c2.Error), c2.Warn, plural(c2.Warn),
		finding.Files(findings), plural(finding.Files(findings)), cfg.Baseline)
	fmt.Println("Commit it. From now on only new slop fails the check.")
	return 0, nil
}

func cmdDebt(ctx context.Context, args []string) (int, error) {
	fs := flag.NewFlagSet("debt", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var c common
	c.bind(fs)
	top := fs.Int("top", 15, "how many rows per table")
	if err := parseFlags(fs, args); err != nil {
		return 2, err
	}

	root, err := resolveRoot(firstNonEmpty(c.root, fs.Arg(0)))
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

	o := c.options(root, cfg)
	o.NoBaseline = true
	out, err := runner.Scan(ctx, o)
	if err != nil {
		return 2, err
	}

	path := cfg.Baseline
	if !strings.HasPrefix(path, "/") {
		path = root + "/" + path
	}
	held, err := baseline.Load(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	fresh, known := held.Filter(out.Findings)

	fmt.Printf("%d finding%s total: %d new, %d held in the baseline.\n\n",
		len(out.Findings), plural(len(out.Findings)), len(fresh), len(known))

	printTally("By rule", finding.TallyBy(out.Findings, func(f finding.Finding) string { return f.RuleID }), *top)
	printTally("By file", finding.TallyBy(out.Findings, func(f finding.Finding) string { return f.Path }), *top)

	if stale := held.Stale(); len(stale) > 0 {
		fmt.Printf("\n%d baseline entr%s no longer match anything. Run `slopcop baseline` to shrink the file.\n",
			len(stale), pluralY(len(stale)))
	}
	return 0, nil
}

func printTally(heading string, rows []finding.Pair, limit int) {
	fmt.Printf("%s\n", heading)
	for i, r := range rows {
		if i >= limit {
			fmt.Printf("  … %d more\n", len(rows)-limit)
			break
		}
		fmt.Printf("  %5d  %s\n", r.Count, r.Name)
	}
	fmt.Println()
}

func cmdDoctor(ctx context.Context, args []string) (int, error) {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "machine-readable output")
	root := fs.String("root", ".", "repository root")
	if err := parseFlags(fs, args); err != nil {
		return 2, err
	}
	abs, err := resolveRoot(*root)
	if err != nil {
		return 2, err
	}
	if walk.IsRepo(abs) {
		abs = walk.Root(abs)
	}
	cfg, cfgPath, err := config.Load(abs)
	if err != nil {
		return 2, err
	}

	reg := rules.All()
	problems := reg.Verify()
	paths, err := walk.List(ctx, walk.Options{Root: abs, Keep: func(p string) bool { return !cfg.Ignored(p) }})
	if err != nil {
		return 2, err
	}
	statuses := adapters.Probe(abs, paths, cfg, adapters.NewToolchain(cfg.Toolchain))

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		code := 0
		if len(problems) > 0 {
			code = 1
		}
		return code, enc.Encode(map[string]any{
			"version":     version.Version,
			"root":        abs,
			"config":      cfgPath,
			"rules":       len(reg.IDs()),
			"selfCheck":   problemStrings(problems),
			"adapters":    statuses,
			"toolchain":   firstNonEmpty(cfg.Toolchain, os.Getenv("SLOPCOP_TOOLCHAIN")),
			"prefilter":   reg.Matcher().Nodes(),
			"alwaysRules": len(reg.Always()),
		})
	}

	printDoctor(abs, cfgPath, cfg.Toolchain, reg, statuses)

	if len(problems) > 0 {
		fmt.Printf("\nSelf-check failed:\n")
		for _, p := range problems {
			fmt.Printf("  %v\n", p)
		}
		return 1, nil
	}
	fmt.Println("\nSelf-check passed: every rule agrees with its own examples.")
	return 0, nil
}

// printDoctor is what somebody reads to find out why an adapter did not run.
func printDoctor(root, cfgPath, toolchain string, reg *rules.Registry, statuses []adapters.Status) {
	fmt.Println(version.String())
	fmt.Printf("root       %s\n", root)
	if cfgPath == "" {
		fmt.Printf("config     none found; using defaults\n")
	} else {
		fmt.Printf("config     %s\n", cfgPath)
	}
	if tc := firstNonEmpty(toolchain, os.Getenv("SLOPCOP_TOOLCHAIN")); tc != "" {
		fmt.Printf("toolchain  %s\n", tc)
	} else {
		fmt.Printf("toolchain  none pinned; resolving linters from PATH\n")
	}
	fmt.Printf("rules      %d, prefilter %d nodes, %d rules run on every line\n",
		len(reg.IDs()), reg.Matcher().Nodes(), len(reg.Always()))

	fmt.Println("\nAdapters")
	for _, st := range statuses {
		mark, detail := "\u00b7", st.Reason
		if st.Available {
			mark, detail = "\u2713", st.Version
		}
		fmt.Printf("  %s %-14s %s\n", mark, st.Name, detail)
	}
	fmt.Println("\nA missing adapter is not an error. Its language falls back to the native")
	fmt.Println("rules, which are less precise about structure and just as strict about slop.")
}

func problemStrings(errs []error) []string {
	out := make([]string, 0, len(errs))
	for _, e := range errs {
		out = append(out, e.Error())
	}
	return out
}

const starterConfig = `# SlopCop policy for this repository.
# Every field is optional. Run "slopcop rules" for the ids.

# Rules to switch off, with the reason in a comment above each one.
disable: []
#  - code/debug-logging   # this is a CLI; printing to stdout is the point

# Change a rule's severity instead of switching it off.
severity: {}
#  prose/hedging: info

# Extra paths to skip, on top of the built-in generated-file list.
ignore: []
#  - "docs/vendor/**"

# error, warn, info or never.
failOn: error

# Above this many added lines a change is too big to review honestly.
maxAddedLines: 1000

# What the contribution policy says about declaring AI assistance: required,
# allowed or forbidden. It sets how an attribution is reported.
# aiDisclosure: required

# Different policy for part of the tree. Later entries win.
overrides: []
#  - paths: ["**/*_test.go", "test/**"]
#    disable: ["comment/redundant", "shape/long-function"]

adapters:
  enabled: true
  # only: [golangci-lint]
  # disable: [clippy]     # clippy has to compile the crate to answer
  timeout: 3m
`

func cmdInit(args []string) (int, error) {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	force := fs.Bool("force", false, "overwrite an existing config")
	if err := parseFlags(fs, args); err != nil {
		return 2, err
	}

	root, err := resolveRoot(fs.Arg(0))
	if err != nil {
		return 2, err
	}
	if walk.IsRepo(root) {
		root = walk.Root(root)
	}

	path := root + "/.slopcop.yaml"
	if _, err := os.Stat(path); err == nil && !*force {
		return 2, fmt.Errorf("%s already exists; pass --force to overwrite it", path)
	}
	if err := os.WriteFile(path, []byte(starterConfig), 0o644); err != nil {
		return 2, err
	}
	fmt.Printf("Wrote %s\n", path)
	fmt.Println("Next: `slopcop` to see what is there, `slopcop baseline` to accept it for now.")
	return 0, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func pluralY(n int) string {
	if n == 1 {
		return "y"
	}
	return "ies"
}
