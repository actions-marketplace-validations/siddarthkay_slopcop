package gh

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/siddarthkay/slopcop/internal/baseline"
	"github.com/siddarthkay/slopcop/internal/config"
	"github.com/siddarthkay/slopcop/internal/diff"
	"github.com/siddarthkay/slopcop/internal/engine"
	"github.com/siddarthkay/slopcop/internal/finding"
	"github.com/siddarthkay/slopcop/internal/report"
	"github.com/siddarthkay/slopcop/internal/source"
)

// CheckName is what the check run is called, and therefore what a branch
// protection rule has to be told to require.
const CheckName = "SlopCop"

// Result is one review or scan, reduced to what the caller reports on.
type Result struct {
	Findings  []finding.Finding
	Baselined []finding.Finding
	Config    *config.Resolved
	Commit    string
	Files     int
	Truncated bool
	Notes     []string
	// Linters names the adapters that contributed, when a checkout was scanned.
	Linters []string
}

// Failed reports whether the result should fail the check.
func (r *Result) Failed() bool { return r.Config.Fails(finding.Tally(r.Findings)) }

// Conclusion is the check run conclusion GitHub expects.
func (r *Result) Conclusion() string {
	if r.Failed() {
		return "failure"
	}
	if len(r.Findings) > 0 {
		return "neutral"
	}
	return "success"
}

// LoadConfig reads a repository's policy at a ref. A repository with no config
// gets the defaults, which is the common case and not a problem.
func LoadConfig(ctx context.Context, c *Client, owner, repo, ref string) (*config.Resolved, error) {
	for _, name := range config.Names {
		data, err := c.FileAt(ctx, owner, repo, name, ref)
		if NotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return config.Parse(data, name)
	}
	return config.Default(), nil
}

// loadBaseline reads a repository's baseline at a ref.
func loadBaseline(ctx context.Context, c *Client, owner, repo, ref, path string) *baseline.Set {
	if path == "" {
		return baseline.Empty()
	}
	data, err := c.FileAt(ctx, owner, repo, path, ref)
	if err != nil {
		return baseline.Empty()
	}
	tmp, err := writeToTemp(data)
	if err != nil {
		return baseline.Empty()
	}
	defer tmp.remove()
	set, err := baseline.Load(tmp.path)
	if err != nil {
		return baseline.Empty()
	}
	return set
}

// Review judges one pull request: what its diff added, what its description
// says, and what its commit messages say. Nothing outside the diff is judged.
func Review(ctx context.Context, c *Client, owner, repo string, pr *PullRequest) (*Result, error) {
	cfg, err := LoadConfig(ctx, c, owner, repo, pr.Head.SHA)
	if err != nil {
		return nil, fmt.Errorf("reading config: %w", err)
	}

	patch, err := c.PullDiff(ctx, owner, repo, pr.Number)
	if err != nil {
		return nil, fmt.Errorf("reading diff: %w", err)
	}

	eng := engine.New("", cfg)
	res := &Result{Config: cfg, Commit: pr.Head.SHA}

	files := diff.Parse(patch)
	var added []*source.File
	for _, f := range files {
		if f.Binary || f.Path == "" || cfg.Ignored(f.Path) {
			continue
		}
		res.Files++
		entries := diff.AddedLines(f.Patch)
		res.Findings = append(res.Findings, eng.LintEntries(f.Path, entries)...)
		added = append(added, source.ParseEntries(f.Path, entries))
	}
	res.Findings = append(res.Findings, eng.LintChange(added)...)

	if judged := pr.Rules(cfg); judged != nil {
		res.Findings = append(res.Findings, eng.LintPullRequest(judged)...)
	}

	messages, err := c.CommitMessages(ctx, owner, repo, pr.Number)
	if err == nil {
		for i, msg := range messages {
			label := fmt.Sprintf("%s%d", finding.CommitLabel, i+1)
			res.Findings = append(res.Findings, eng.LintText(msg, label)...)
		}
	}

	baselineSet := loadBaseline(ctx, c, owner, repo, pr.Head.SHA, cfg.Baseline)
	res.Findings, res.Baselined = baselineSet.Filter(res.Findings)
	finding.Sort(res.Findings)
	return res, nil
}

// ScanRepo reads a whole repository at a commit, by downloading it once.
func ScanRepo(ctx context.Context, c *Client, owner, repo, sha string) (*Result, error) {
	cfg, err := LoadConfig(ctx, c, owner, repo, sha)
	if err != nil {
		return nil, fmt.Errorf("reading config: %w", err)
	}
	if !cfg.Scan {
		return nil, nil
	}

	archive, err := c.Tarball(ctx, owner, repo, sha)
	if err != nil {
		return nil, fmt.Errorf("downloading tarball: %w", err)
	}
	files, truncated, err := extract(archive, cfg)
	if err != nil {
		return nil, fmt.Errorf("reading tarball: %w", err)
	}

	eng := engine.New("", cfg)
	scanned, err := eng.ScanFiles(ctx, files)
	if err != nil {
		return nil, err
	}

	res := &Result{
		Config:    cfg,
		Commit:    sha,
		Files:     scanned.Stats.Files,
		Truncated: truncated,
	}
	baselineSet := loadBaseline(ctx, c, owner, repo, sha, cfg.Baseline)
	res.Findings, res.Baselined = baselineSet.Filter(scanned.Findings)
	if truncated {
		res.Notes = append(res.Notes, "Scan was truncated: the repository is above the file cap.")
	}
	return res, nil
}

// maxTarFiles bounds one scan. A repository above it is scanned as far as the
// cap and says so, rather than silently reporting on a subset.
const maxTarFiles = 50_000

// extract reads a GitHub tarball. Every path inside it is prefixed with
// "owner-repo-sha/", which is stripped so paths match what the repository
// calls them.
func extract(archive []byte, cfg *config.Resolved) ([]engine.MemFile, bool, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, false, err
	}
	defer gz.Close()

	var files []engine.MemFile
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false, err
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}

		path := stripArchiveRoot(header.Name)
		if path == "" || cfg.Ignored(path) {
			continue
		}
		if cfg.MaxFileBytes > 0 && header.Size > int64(cfg.MaxFileBytes) {
			continue
		}
		if len(files) >= maxTarFiles {
			return files, true, nil
		}

		content := make([]byte, header.Size)
		if _, err := io.ReadFull(reader, content); err != nil {
			continue
		}
		files = append(files, engine.MemFile{Path: path, Content: content})
	}
	return files, false, nil
}

func stripArchiveRoot(name string) string {
	if i := strings.IndexByte(name, '/'); i >= 0 {
		return name[i+1:]
	}
	return ""
}

// Annotations turns findings into the inline comments GitHub renders on a diff.
func Annotations(findings []finding.Finding) []Annotation {
	out := make([]Annotation, 0, len(findings))
	for _, f := range findings {
		if f.Line <= 0 || !f.InTree() {
			continue
		}
		level := "warning"
		switch f.Severity {
		case finding.Error:
			level = "failure"
		case finding.Info:
			level = "notice"
		}
		out = append(out, Annotation{
			Path:            f.Path,
			StartLine:       f.Line,
			EndLine:         f.Line,
			AnnotationLevel: level,
			Title:           f.RuleID,
			Message:         f.Message,
			RawDetails:      f.Snippet,
		})
	}
	return out
}

// PostReview writes the check run and the sticky comment for one review.
func PostReview(ctx context.Context, c *Client, owner, repo string, pr *PullRequest, res *Result) error {
	in := report.Input{
		Findings:  res.Findings,
		Baselined: res.Baselined,
		Commit:    res.Commit,
		Notes:     res.Notes,
		Failed:    res.Failed(),
	}
	summary := report.Summary(in)

	err := c.CreateCheckRun(ctx, owner, repo, CheckRun{
		Name:       CheckName,
		HeadSHA:    pr.Head.SHA,
		Status:     "completed",
		Conclusion: res.Conclusion(),
		Output: CheckRunOutput{
			Title:       report.Title(res.Findings),
			Summary:     strings.TrimSpace(strings.TrimPrefix(summary, report.Marker)),
			Annotations: Annotations(res.Findings),
		},
	})
	if err != nil {
		return fmt.Errorf("check run: %w", err)
	}

	if !res.Config.Comment {
		return nil
	}
	return c.UpsertComment(ctx, owner, repo, pr.Number, report.Marker, summary)
}

// tempFile is a tiny helper so the baseline loader can reuse the on-disk
// parser rather than growing a second entry point.
type tempFile struct {
	path   string
	remove func()
}

func writeToTemp(data []byte) (*tempFile, error) {
	f, err := createTemp()
	if err != nil {
		return nil, err
	}
	if _, err := f.file.Write(data); err != nil {
		f.remove()
		return nil, err
	}
	if err := f.file.Close(); err != nil {
		f.remove()
		return nil, err
	}
	return &tempFile{path: f.path, remove: f.remove}, nil
}
