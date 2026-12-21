package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/siddarthkay/slopcop/internal/gh"
	"github.com/siddarthkay/slopcop/internal/report"
	"github.com/siddarthkay/slopcop/internal/runner"
)

// cmdReview judges a pull request through the API. It is the path for a CI job
// that has a token but no App, and for checking a colleague's pull request from
// a terminal.
func cmdReview(ctx context.Context, args []string) (int, error) {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var c common
	c.bind(fs)
	repoFlag := fs.String("repo", "", "owner/name (default: from GITHUB_REPOSITORY or the git remote)")
	post := fs.Bool("post", false, "post a check run and a comment, instead of printing")
	if err := parseFlags(fs, args); err != nil {
		return 2, err
	}

	number, err := strconv.Atoi(fs.Arg(0))
	if err != nil {
		return 2, fmt.Errorf("review needs a pull request number")
	}

	owner, name, err := resolveRepo(*repoFlag)
	if err != nil {
		return 2, err
	}
	token := githubToken()
	if token == "" {
		return 2, fmt.Errorf("no GitHub token: set GITHUB_TOKEN, or run `gh auth login`")
	}

	client := gh.NewTokenClient(token)
	pr, err := client.PullRequest(ctx, owner, name, number)
	if err != nil {
		return 2, err
	}
	res, err := gh.Review(ctx, client, owner, name, pr)
	if err != nil {
		return 2, err
	}

	if *post {
		if err := gh.PostReview(ctx, client, owner, name, pr, res); err != nil {
			return 2, err
		}
		fmt.Fprintf(os.Stderr, "posted check run and comment on %s/%s#%d\n", owner, name, number)
	}

	out := &runner.Outcome{
		Findings:  res.Findings,
		Baselined: res.Baselined,
		Commit:    res.Commit,
		Failed:    res.Failed(),
		Notes:     res.Notes,
	}
	return c.emit(out, fmt.Sprintf("%s/%s#%d, %d changed file%s",
		owner, name, number, res.Files, plural(res.Files)))
}

// cmdInventory keeps the standing issue without the App: from a terminal, or
// from a scheduled job that has a token. It prints the issue unless told to
// post it, because an issue on a public repository notifies people.
func cmdInventory(ctx context.Context, args []string) (int, error) {
	fs := flag.NewFlagSet("inventory", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	repoFlag := fs.String("repo", "", "owner/name (default: from GITHUB_REPOSITORY or the git remote)")
	post := fs.Bool("post", false, "open or update the issue, instead of printing it")
	scanned := fs.String("report", "", "report written by `slopcop scan --format json` on a checkout, instead of reading the repository through the API")
	if err := parseFlags(fs, args); err != nil {
		return 2, err
	}

	options := gh.ReportOptions{Force: true, Standalone: true, RunURL: runURL()}
	if *scanned != "" {
		data, err := os.ReadFile(*scanned)
		if err != nil {
			return 2, err
		}
		in, err := report.ReadJSON(data)
		if err != nil {
			return 2, fmt.Errorf("reading %s: %w", *scanned, err)
		}
		if in.Commit == "" {
			return 2, fmt.Errorf("%s names no commit: scan a git checkout", *scanned)
		}
		options.Scanned = &gh.Result{
			Findings: in.Findings, Baselined: in.Baselined, Commit: in.Commit, Notes: in.Notes, Linters: in.Linters,
		}
	}

	owner, name, err := resolveRepo(*repoFlag)
	if err != nil {
		return 2, err
	}
	token := githubToken()
	if token == "" {
		return 2, fmt.Errorf("no GitHub token: set GITHUB_TOKEN, or run `gh auth login`")
	}

	client := gh.NewTokenClient(token)
	repo, err := client.Repo(ctx, owner, name)
	if err != nil {
		return 2, err
	}
	if *post {
		options.Full = os.Stdout
	} else {
		options.Preview = os.Stdout
	}
	if _, err := gh.ReportRepo(ctx, client, *repo, options); err != nil {
		return 2, err
	}
	if *post {
		fmt.Fprintf(os.Stderr, "inventory of %s is up to date\n", repo.FullName)
	} else {
		fmt.Fprintln(os.Stderr, "preview only: nothing was posted. Pass --post to open or update the issue.")
	}
	return 0, nil
}

// runURL is the workflow run this process is part of, when it is in one.
func runURL() string {
	server, repo, run := os.Getenv("GITHUB_SERVER_URL"), os.Getenv("GITHUB_REPOSITORY"), os.Getenv("GITHUB_RUN_ID")
	if server == "" || repo == "" || run == "" {
		return ""
	}
	return fmt.Sprintf("%s/%s/actions/runs/%s", server, repo, run)
}

// cmdComment posts a report somebody else produced. It is separate from the
// scan so that the scan, and the linters it runs, never hold the token.
func cmdComment(ctx context.Context, args []string) (int, error) {
	fs := flag.NewFlagSet("comment", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	repoFlag := fs.String("repo", "", "owner/name (default: from GITHUB_REPOSITORY or the git remote)")
	path := fs.String("report", "", "report written by --format json")
	if err := parseFlags(fs, args); err != nil {
		return 2, err
	}
	number, err := strconv.Atoi(fs.Arg(0))
	if err != nil {
		return 2, fmt.Errorf("comment needs a pull request number")
	}
	data, err := os.ReadFile(*path)
	if err != nil {
		return 2, fmt.Errorf("comment needs --report: %w", err)
	}
	in, err := report.ReadJSON(data)
	if err != nil {
		return 2, fmt.Errorf("reading %s: %w", *path, err)
	}
	owner, name, err := resolveRepo(*repoFlag)
	if err != nil {
		return 2, err
	}
	token := githubToken()
	if token == "" {
		return 2, fmt.Errorf("no GitHub token: set GITHUB_TOKEN, or run `gh auth login`")
	}
	if err := gh.NewTokenClient(token).CommentReport(ctx, owner, name, number, in); err != nil {
		return 2, err
	}
	return 0, nil
}

// resolveRepo works out which repository is meant: the flag, the variable a
// workflow already sets, or the origin remote.
func resolveRepo(flagValue string) (string, string, error) {
	slug := flagValue
	if slug == "" {
		slug = os.Getenv("GITHUB_REPOSITORY")
	}
	if slug == "" {
		out, err := exec.Command("git", "remote", "get-url", "origin").Output()
		if err == nil {
			slug = parseRemote(strings.TrimSpace(string(out)))
		}
	}
	owner, name, ok := strings.Cut(slug, "/")
	if !ok || owner == "" || name == "" {
		return "", "", fmt.Errorf("could not work out the repository: pass --repo owner/name")
	}
	return owner, strings.TrimSuffix(name, ".git"), nil
}

func parseRemote(url string) string {
	url = strings.TrimSuffix(url, ".git")
	if i := strings.Index(url, "github.com"); i >= 0 {
		rest := url[i+len("github.com"):]
		return strings.TrimLeft(rest, ":/")
	}
	return ""
}

// githubToken finds a token the way everything else does: the environment
// first, then whatever `gh` has already logged in with.
func githubToken() string {
	for _, name := range []string{"GITHUB_TOKEN", "GH_TOKEN", "SLOPCOP_GITHUB_TOKEN"} {
		if v := os.Getenv(name); v != "" {
			return v
		}
	}
	out, err := exec.Command("gh", "auth", "token").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func cmdServe(ctx context.Context, args []string) (int, error) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	addr := fs.String("addr", envOr("SLOPCOP_ADDR", ":3000"), "listen address")
	sweep := fs.Duration("sweep", envDuration("SWEEP_INTERVAL", 24*time.Hour),
		"how often to re-inventory every repository; 0 turns it off")
	concurrent := fs.Int("concurrent", 4, "how many events to handle at once")
	if err := parseFlags(fs, args); err != nil {
		return 2, err
	}

	appID := os.Getenv("APP_ID")
	key := os.Getenv("PRIVATE_KEY")
	secret := os.Getenv("WEBHOOK_SECRET")
	if keyPath := os.Getenv("PRIVATE_KEY_PATH"); key == "" && keyPath != "" {
		data, err := os.ReadFile(keyPath)
		if err != nil {
			return 2, err
		}
		key = string(data)
	}
	for name, value := range map[string]string{
		"APP_ID": appID, "PRIVATE_KEY (or PRIVATE_KEY_PATH)": key, "WEBHOOK_SECRET": secret,
	} {
		if value == "" {
			return 2, fmt.Errorf("%s is not set", name)
		}
	}

	app, err := gh.NewApp(appID, key)
	if err != nil {
		return 2, err
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	server := &gh.Server{
		App:           app,
		Secret:        secret,
		Log:           logger,
		SweepInterval: *sweep,
		MaxConcurrent: *concurrent,
	}
	server.StartSweeps(ctx)

	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	logger.Info("slopcop starting", "detail", server.Describe(*addr))

	errs := make(chan error, 1)
	go func() { errs <- httpServer.ListenAndServe() }()

	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdown)
		logger.Info("slopcop stopped")
		return 0, nil
	case err := <-errs:
		if err != nil && err != http.ErrServerClosed {
			return 2, err
		}
		return 0, nil
	}
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func envDuration(name string, fallback time.Duration) time.Duration {
	v := os.Getenv(name)
	if v == "" {
		return fallback
	}
	// Accept a bare number of hours, which is how the older deployment
	// documented it.
	if hours, err := strconv.Atoi(v); err == nil {
		return time.Duration(hours) * time.Hour
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}
