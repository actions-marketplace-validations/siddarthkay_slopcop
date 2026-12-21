// Command slopcop finds unreviewed AI slop and fails the build over it.
//
// The same rules run in three places: a developer's terminal, a CI job, and the
// GitHub App. There is one engine and one config file, so a verdict never
// depends on where it was asked for.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/siddarthkay/slopcop/internal/version"
)

const usage = `slopcop — fail the build when a change ships unreviewed AI slop

  slopcop [path]              scan a checked-out repository (default .)
  slopcop diff [base-ref]     scan only what a branch added, or a diff on stdin
  slopcop review <n>          scan a pull request through the GitHub API
  slopcop comment <n>         put a JSON report in the pull request's one comment
  slopcop inventory           preview one issue listing every finding already there
  slopcop baseline            record today's findings so only new slop fails
  slopcop debt                what the baseline is holding
  slopcop rules [id]          every rule, or one in detail
  slopcop explain <id>        why a rule exists, with worked examples
  slopcop doctor              what is installed and what that means
  slopcop init                write a starter .slopcop.yaml
  slopcop serve               run the GitHub App webhook server
  slopcop version

Flags (scan and diff):
  --format <name>   pretty, json, sarif, github, markdown, checkstyle, quiet
  --output <file>   write the report to a file instead of stdout
  --root <dir>      repository root (default: the enclosing work tree)
  --config <file>   config file, overriding the one found in the root
  --fail-on <sev>   error, warn, info or never; overrides the config
  --workers <n>     parallelism (default: one per core)
  --no-adapters     native rules only, do not shell out to linters
  --no-cache        ignore and do not write the result cache
  --no-baseline     judge every finding, including the ones already accepted
  --limit <n>       list at most n findings
  --quiet           print the summary line only
  --verbose         say what was skipped and why
  --[no-]color      force ANSI colour on or off

Exit status is 0 when clean, 1 when the run fails its threshold, 2 on a usage
or environment error.`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	code, err := run(ctx, os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "slopcop: %v\n", err)
		if code == 0 {
			code = 2
		}
	}
	os.Exit(code)
}

// commands maps a subcommand to its handler. A table rather than a switch, so
// adding one is a line and the dispatch stays flat.
var commands = map[string]func(context.Context, []string) (int, error){
	"diff":      cmdDiff,
	"review":    cmdReview,
	"scan":      cmdScan,
	"inventory": cmdInventory,
	"comment":   cmdComment,
	"baseline":  cmdBaseline,
	"debt":      cmdDebt,
	"doctor":    cmdDoctor,
	"serve":     cmdServe,
	"rules":     func(_ context.Context, a []string) (int, error) { return cmdRules(a) },
	"explain":   func(_ context.Context, a []string) (int, error) { return cmdExplain(a) },
	"init":      func(_ context.Context, a []string) (int, error) { return cmdInit(a) },
}

func run(ctx context.Context, args []string) (int, error) {
	if len(args) == 0 {
		return cmdScan(ctx, args)
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Println(usage)
		return 0, nil
	case "version", "--version":
		fmt.Println(version.String())
		return 0, nil
	}
	if handler, ok := commands[args[0]]; ok {
		return handler(ctx, args[1:])
	}
	// No subcommand: the argument is a path to scan.
	return cmdScan(ctx, args)
}

// parseFlags accepts flags on either side of the positional arguments. The
// standard library stops at the first positional, so `slopcop . --format json`
// would otherwise drop the flag without a word.
func parseFlags(fs *flag.FlagSet, args []string) error {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		consumed := len(args) - len(rest)
		if consumed > 0 && args[consumed-1] == "--" {
			positional = append(positional, rest...)
			break
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
	return fs.Parse(append([]string{"--"}, positional...))
}

// resolveRoot turns a target into the repository root to scan. A path inside a
// work tree scans the whole tree, because config, baseline and ignore rules all
// live at the top and a scan rooted halfway down would silently use none of
// them.
func resolveRoot(target string) (string, error) {
	if target == "" {
		target = "."
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", fmt.Errorf("no such path: %s", target)
	}
	dir := target
	if !info.IsDir() {
		dir = filepath.Dir(target)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	return abs, nil
}

var errFailed = errors.New("findings above the failure threshold")
