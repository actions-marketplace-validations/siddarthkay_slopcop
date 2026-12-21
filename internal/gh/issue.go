package gh

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/siddarthkay/slopcop/internal/finding"
	"github.com/siddarthkay/slopcop/internal/report"
	"github.com/siddarthkay/slopcop/internal/version"
)

// The standing issue is also the database. Its body carries a JSON marker with
// the last scanned commit and the offender ledger, so SlopCop keeps no storage
// of its own, a scan is idempotent, and the history survives a redeploy.
const (
	// Label is the label the standing issue carries.
	Label = "slopcop"
	// IssueTitle is its title, rewritten on every update so a renamed issue
	// comes back.
	IssueTitle = "SlopCop: slop inventory"

	// GitHub refuses an issue body over 65536 characters.
	issueLimit = 60000

	listedOffenders  = 10
	maxOffenses      = 20
	offenseRetention = 90 * 24 * time.Hour
)

var stateMarker = regexp.MustCompile(`(?s)<!-- slopcop:state (.*?) -->`)

// State is what the issue body remembers between runs.
type State struct {
	SHA       string    `json:"sha"`
	ScannedAt string    `json:"scannedAt"`
	Counts    Counts    `json:"counts"`
	Offenses  []Offense `json:"offenses"`
	// First is the oldest scan the counts can still be compared with.
	First *Mark `json:"first,omitempty"`
	// Tools is what did the judging. Counts from different tools are not a
	// trend, they are a different question.
	Tools string `json:"tools,omitempty"`
}

// Mark is the tally at one moment.
type Mark struct {
	At     string `json:"at"`
	Counts Counts `json:"counts"`
}

func (m *Mark) snapshot() *report.Snapshot {
	if m == nil {
		return nil
	}
	at, err := time.Parse(time.RFC3339, m.At)
	if err != nil {
		return nil
	}
	return &report.Snapshot{At: at, Counts: finding.Counts{Error: m.Counts.Error, Warn: m.Counts.Warn, Info: m.Counts.Info}}
}

// Counts is the tally at the last scan.
type Counts struct {
	Error int `json:"error"`
	Warn  int `json:"warn"`
	Info  int `json:"info"`
}

// Offense is a pull request merged while SlopCop's findings were still open.
// SlopCop said so on the pull request and was ignored, so the ledger records
// who decided that.
type Offense struct {
	PR       int    `json:"pr"`
	Author   string `json:"author"`
	Findings int    `json:"findings"`
	MergedAt string `json:"mergedAt"`
}

// ReadState pulls the marker out of an issue body.
func ReadState(body string) *State {
	match := stateMarker.FindStringSubmatch(body)
	if match == nil {
		return nil
	}
	var s State
	if err := json.Unmarshal([]byte(match[1]), &s); err != nil {
		return nil
	}
	return &s
}

// ReportOptions control one update of a repository's standing issue.
type ReportOptions struct {
	// Force rescans even when the default branch has not moved.
	Force bool
	// Offense, when set, is recorded in the ledger.
	Offense *Offense
	// Standalone means no App is listening, so the issue must not offer its
	// comment commands.
	Standalone bool
	// Preview, when set, receives the issue body and nothing is written to
	// GitHub.
	Preview io.Writer
	// Full, when set, receives the report with nothing shortened to fit an
	// issue.
	Full io.Writer
	// Scanned is a scan somebody already ran on a checkout, linters included.
	// Without it the repository is read through the API with the native rules.
	Scanned *Result
	// RunURL links the issue to the workflow run that wrote it.
	RunURL string
	// Now is injectable so retention can be tested without waiting ninety days.
	Now time.Time
}

// ReportRepo scans a repository and brings its issue up to date. When nothing
// has landed on the default branch and nobody has offended, it costs two API
// calls and no scan, which is what keeps an organisation-wide sweep cheap.
func ReportRepo(ctx context.Context, c *Client, repo Repo, o ReportOptions) (*Result, error) {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	owner := repo.Owner.Login

	existing, err := c.FindIssue(ctx, owner, repo.Name, Label, "<!-- slopcop:state")
	if err != nil && !NotFound(err) {
		return nil, err
	}
	var previous *State
	if existing != nil {
		previous = ReadState(existing.Body)
	}

	res := o.Scanned
	if res == nil {
		sha, err := c.HeadSHA(ctx, owner, repo.Name, repo.DefaultBranch)
		if err != nil {
			return nil, err
		}
		if !o.Force && o.Offense == nil && previous != nil && previous.SHA == sha {
			return nil, nil
		}
		res, err = ScanRepo(ctx, c, owner, repo.Name, sha)
		if err != nil || res == nil {
			return nil, err
		}
	}

	state, inv := describe(repo, res, previous, o)

	marker, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	prefix := fmt.Sprintf("<!-- slopcop:state %s -->\n", marker)
	if o.Full != nil {
		if _, err := io.WriteString(o.Full, report.RenderInventory(inv)); err != nil {
			return nil, err
		}
	}
	inv.Limit = issueLimit - len(prefix)
	body := prefix + report.RenderInventory(inv)
	if o.Preview != nil {
		_, err := io.WriteString(o.Preview, body)
		return res, err
	}

	if err := upsertIssue(ctx, c, issueUpdate{
		Owner:       owner,
		Repo:        repo.Name,
		Existing:    existing,
		Body:        body,
		Outstanding: len(res.Findings) + len(state.Offenses),
	}); err != nil {
		return nil, err
	}
	return res, nil
}

// describe turns one scan into what the issue remembers and what it says.
func describe(repo Repo, res *Result, previous *State, o ReportOptions) (State, report.Inventory) {
	var carried []Offense
	if previous != nil {
		carried = previous.Offenses
	}
	tally := finding.Tally(res.Findings)
	now := Mark{At: o.Now.UTC().Format(time.RFC3339), Counts: Counts{Error: tally.Error, Warn: tally.Warn, Info: tally.Info}}
	state := State{
		SHA:       res.Commit,
		ScannedAt: now.At,
		Counts:    now.Counts,
		Offenses:  mergeOffenses(carried, o.Offense, o.Now),
		First:     &now,
		Tools:     strings.TrimSpace(version.Version + " " + strings.Join(res.Linters, ",")),
	}
	inv := report.Inventory{
		Input: report.Input{
			Findings:   res.Findings,
			Baselined:  res.Baselined,
			Commit:     res.Commit,
			Notes:      res.Notes,
			Linters:    res.Linters,
			Standalone: o.Standalone,
		},
		RepoURL:   repo.HTMLURL,
		RunURL:    o.RunURL,
		Version:   version.Version,
		At:        o.Now.UTC(),
		Offenders: offenderTable(state.Offenses),
	}

	// The trend carries forward only when the last scan asked the same
	// question. A scan by an older SlopCop recorded no tools, and counts as a
	// change.
	switch {
	case previous == nil:
	case previous.Tools != state.Tools:
		inv.ToolsChanged = true
	default:
		last := Mark{At: previous.ScannedAt, Counts: previous.Counts}
		state.First = &last
		if previous.First != nil {
			state.First = previous.First
		}
		inv.Previous, inv.First = last.snapshot(), state.First.snapshot()
	}
	return state, inv
}

// mergeOffenses folds a new offense in, drops the ones past retention, and caps
// the list. A ledger that grows forever stops being read.
func mergeOffenses(existing []Offense, add *Offense, now time.Time) []Offense {
	cutoff := now.Add(-offenseRetention)
	kept := make([]Offense, 0, len(existing)+1)
	for _, o := range existing {
		if add != nil && o.PR == add.PR {
			continue
		}
		merged, err := time.Parse(time.RFC3339, o.MergedAt)
		if err != nil || merged.Before(cutoff) {
			continue
		}
		kept = append(kept, o)
	}
	if add != nil {
		kept = append(kept, *add)
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].MergedAt > kept[j].MergedAt })
	if len(kept) > maxOffenses {
		kept = kept[:maxOffenses]
	}
	return kept
}

func offenderTable(offenses []Offense) string {
	if len(offenses) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("| PR | Author | Findings | Merged |\n|---|---|---|---|\n")
	for i, o := range offenses {
		if i >= listedOffenders {
			break
		}
		day := o.MergedAt
		if len(day) >= 10 {
			day = day[:10]
		}
		fmt.Fprintf(&b, "| #%d | @%s | %d | %s |\n", o.PR, o.Author, o.Findings, day)
	}
	return b.String()
}

// issueUpdate is what one rewrite of the standing issue needs to know.
type issueUpdate struct {
	Owner    string
	Repo     string
	Existing *Issue
	Body     string
	// Outstanding decides whether the issue is open: findings still in the tree
	// plus offenders still in the ledger.
	Outstanding int
}

func upsertIssue(ctx context.Context, c *Client, u issueUpdate) error {
	if err := c.EnsureLabel(ctx, u.Owner, u.Repo, LabelSpec{
		Name: Label, Colour: "b60205", Description: "Slop found by SlopCop",
	}); err != nil {
		return err
	}
	if u.Existing == nil {
		if u.Outstanding == 0 {
			// Nothing to say and nowhere it was said before. Opening a clean
			// issue just to close it is noise.
			return nil
		}
		return c.CreateIssue(ctx, u.Owner, u.Repo, NewIssue{Title: IssueTitle, Body: u.Body, Label: Label})
	}
	state := "closed"
	if u.Outstanding > 0 {
		state = "open"
	}
	return c.UpdateIssue(ctx, u.Owner, u.Repo, u.Existing.Number,
		NewIssue{Title: IssueTitle, Body: u.Body, State: state})
}

// RecordMerge is called when a pull request is merged. If SlopCop still had
// findings open against it, the repository is rescanned and the author goes in
// the ledger, so the inventory reflects what landed rather than what was
// promised.
func RecordMerge(ctx context.Context, c *Client, repo Repo, pr *PullRequest) (*Result, error) {
	res, err := Review(ctx, c, repo.Owner.Login, repo.Name, pr)
	if err != nil {
		return nil, err
	}
	if len(res.Findings) == 0 {
		return ReportRepo(ctx, c, repo, ReportOptions{})
	}
	return ReportRepo(ctx, c, repo, ReportOptions{Offense: &Offense{
		PR:       pr.Number,
		Author:   pr.User.Login,
		Findings: len(res.Findings),
		MergedAt: pr.MergedAt,
	}})
}

// SweepResult is what one pass over an installation produced.
type SweepResult struct {
	Scanned []string
	Failed  []SweepFailure
}

// SweepFailure names a repository that could not be scanned and why. One broken
// repository must not stop a sweep, so failures come back as data rather than
// disappearing into a log line.
type SweepFailure struct {
	Repo   string
	Reason string
}

// Sweep updates every repository an installation can see.
func Sweep(ctx context.Context, app *App, force bool, log func(string, ...any)) (*SweepResult, error) {
	installations, err := app.Installations(ctx)
	if err != nil {
		return nil, err
	}
	out := &SweepResult{}

	for _, inst := range installations {
		client := app.InstallationClient(inst.ID)
		repos, err := client.Repos(ctx)
		if err != nil {
			out.Failed = append(out.Failed, SweepFailure{inst.Account.Login, err.Error()})
			continue
		}
		for _, repo := range repos {
			if repo.Archived || repo.Disabled || repo.Fork {
				continue
			}
			select {
			case <-ctx.Done():
				return out, ctx.Err()
			default:
			}
			if _, err := ReportRepo(ctx, client, repo, ReportOptions{Force: force}); err != nil {
				out.Failed = append(out.Failed, SweepFailure{repo.FullName, err.Error()})
				continue
			}
			out.Scanned = append(out.Scanned, repo.FullName)
			if log != nil {
				log("swept %s", repo.FullName)
			}
		}
	}
	return out, nil
}

// createTemp is separated so the baseline loader in review.go can reuse the
// on-disk parser without duplicating it.
type tempHandle struct {
	file   *os.File
	path   string
	remove func()
}

func createTemp() (*tempHandle, error) {
	f, err := os.CreateTemp("", "slopcop-baseline-*.json")
	if err != nil {
		return nil, err
	}
	return &tempHandle{file: f, path: f.Name(), remove: func() { os.Remove(f.Name()) }}, nil
}
