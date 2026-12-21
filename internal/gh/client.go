// Package gh talks to GitHub: as an App over webhooks, and as a plain token
// client from CI. It is written against net/http directly because SlopCop uses
// about a dozen endpoints, and a dozen endpoints is less code than the seam a
// full SDK would add.
package gh

import (
	"bytes"
	"cmp"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/siddarthkay/slopcop/internal/config"
	"github.com/siddarthkay/slopcop/internal/report"
	"github.com/siddarthkay/slopcop/internal/rules"
)

// APIBase is overridable for GitHub Enterprise, which sets this variable in
// every workflow.
var APIBase = cmp.Or(os.Getenv("GITHUB_API_URL"), "https://api.github.com")

// Client is an authenticated GitHub client.
type Client struct {
	HTTP  *http.Client
	Token func(ctx context.Context) (string, error)
	Base  string
}

// NewTokenClient authenticates with a fixed token: a PAT, or the
// GITHUB_TOKEN a workflow already has.
func NewTokenClient(token string) *Client {
	return &Client{
		HTTP:  &http.Client{Timeout: 60 * time.Second},
		Token: func(context.Context) (string, error) { return token, nil },
		Base:  APIBase,
	}
}

func (c *Client) base() string {
	if c.Base != "" {
		return c.Base
	}
	return APIBase
}

// Error carries a GitHub failure with enough context to act on.
type Error struct {
	Status int
	Method string
	Path   string
	Body   string
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s %s: %d %s", e.Method, e.Path, e.Status, e.Body)
}

// NotFound reports whether an error was a 404, which is often a normal answer:
// no config file, no standing issue yet.
func NotFound(err error) bool {
	var ghErr *Error
	return errors.As(err, &ghErr) && ghErr.Status == http.StatusNotFound
}

func (c *Client) do(ctx context.Context, method, path string, body any, accept string) ([]byte, *http.Response, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
		reader = bytes.NewReader(encoded)
	}

	target := path
	if !strings.HasPrefix(path, "http") {
		target = c.base() + path
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, nil, err
	}

	token, err := c.Token(ctx)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "slopcop")
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	req.Header.Set("Accept", accept)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp, err
	}
	if resp.StatusCode >= 300 {
		body := string(data)
		if len(body) > 500 {
			body = body[:500]
		}
		return nil, resp, &Error{Status: resp.StatusCode, Method: method, Path: path, Body: body}
	}
	return data, resp, nil
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	data, _, err := c.do(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	data, _, err := c.do(ctx, http.MethodPost, path, body, "")
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

func (c *Client) patch(ctx context.Context, path string, body, out any) error {
	data, _, err := c.do(ctx, http.MethodPatch, path, body, "")
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

// paginate walks a list endpoint, appending each page. GitHub caps a page at
// 100 and reports the next one in a Link header.
func (c *Client) paginate(ctx context.Context, path string, each func(page []byte) error) error {
	next := path
	if !strings.Contains(next, "per_page=") {
		sep := "?"
		if strings.Contains(next, "?") {
			sep = "&"
		}
		next += sep + "per_page=100"
	}
	for next != "" {
		data, resp, err := c.do(ctx, http.MethodGet, next, nil, "")
		if err != nil {
			return err
		}
		if err := each(data); err != nil {
			return err
		}
		next = nextLink(resp.Header.Get("Link"))
	}
	return nil
}

func nextLink(header string) string {
	for _, part := range strings.Split(header, ",") {
		segments := strings.Split(strings.TrimSpace(part), ";")
		if len(segments) < 2 {
			continue
		}
		if !strings.Contains(segments[1], `rel="next"`) {
			continue
		}
		return strings.Trim(strings.TrimSpace(segments[0]), "<>")
	}
	return ""
}

// App authentication, from here down.

// App mints installation tokens from a GitHub App's private key.
type App struct {
	ID  string
	key *rsa.PrivateKey

	HTTP *http.Client
	Base string

	mu     sync.Mutex
	tokens map[int64]cachedToken
}

type cachedToken struct {
	value   string
	expires time.Time
}

// NewApp parses a PEM private key. GitHub hands out PKCS#1; some deployment
// pipelines re-encode it as PKCS#8, so both are accepted.
func NewApp(appID, pemKey string) (*App, error) {
	// A key passed through an environment variable usually arrives with its
	// newlines escaped.
	pemKey = strings.ReplaceAll(pemKey, `\n`, "\n")

	block, _ := pem.Decode([]byte(pemKey))
	if block == nil {
		return nil, errors.New("private key is not PEM")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return &App{ID: appID, key: key, HTTP: &http.Client{Timeout: 60 * time.Second}, tokens: map[int64]cachedToken{}}, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("private key: %w", err)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("private key is not RSA")
	}
	return &App{ID: appID, key: key, HTTP: &http.Client{Timeout: 60 * time.Second}, tokens: map[int64]cachedToken{}}, nil
}

// jwt signs a short-lived App token. GitHub allows ten minutes; SlopCop asks
// for nine, and backdates by a minute so a slow clock does not reject it.
func (a *App) jwt() (string, error) {
	now := time.Now()
	header := map[string]string{"alg": "RS256", "typ": "JWT"}
	claims := map[string]any{
		"iat": now.Add(-time.Minute).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": a.ID,
	}

	encode := func(v any) (string, error) {
		data, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		return base64.RawURLEncoding.EncodeToString(data), nil
	}
	h, err := encode(header)
	if err != nil {
		return "", err
	}
	p, err := encode(claims)
	if err != nil {
		return "", err
	}

	signing := h + "." + p
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// AppClient is a client authenticated as the App itself, for the endpoints that
// are about installations rather than about code.
func (a *App) AppClient() *Client {
	return &Client{
		HTTP:  a.HTTP,
		Base:  a.Base,
		Token: func(context.Context) (string, error) { return a.jwt() },
	}
}

// InstallationClient is a client scoped to one installation. Tokens last an
// hour; this refreshes at fifty minutes so a long sweep never trips over an
// expiry mid-repository.
func (a *App) InstallationClient(id int64) *Client {
	return &Client{
		HTTP: a.HTTP,
		Base: a.Base,
		Token: func(ctx context.Context) (string, error) {
			a.mu.Lock()
			cached, ok := a.tokens[id]
			a.mu.Unlock()
			if ok && time.Until(cached.expires) > 10*time.Minute {
				return cached.value, nil
			}

			var out struct {
				Token     string    `json:"token"`
				ExpiresAt time.Time `json:"expires_at"`
			}
			if err := a.AppClient().post(ctx,
				fmt.Sprintf("/app/installations/%d/access_tokens", id), nil, &out); err != nil {
				return "", err
			}

			a.mu.Lock()
			a.tokens[id] = cachedToken{out.Token, out.ExpiresAt}
			a.mu.Unlock()
			return out.Token, nil
		},
	}
}

// Installation is one place the App is installed.
type Installation struct {
	ID      int64 `json:"id"`
	Account struct {
		Login string `json:"login"`
	} `json:"account"`
}

// Installations lists everywhere the App is installed.
func (a *App) Installations(ctx context.Context) ([]Installation, error) {
	var all []Installation
	err := a.AppClient().paginate(ctx, "/app/installations", func(page []byte) error {
		var batch []Installation
		if err := json.Unmarshal(page, &batch); err != nil {
			return err
		}
		all = append(all, batch...)
		return nil
	})
	return all, err
}

// Repo is the subset of a repository SlopCop reads.
type Repo struct {
	FullName      string `json:"full_name"`
	HTMLURL       string `json:"html_url"`
	Name          string `json:"name"`
	DefaultBranch string `json:"default_branch"`
	Archived      bool   `json:"archived"`
	Disabled      bool   `json:"disabled"`
	Fork          bool   `json:"fork"`
	Owner         struct {
		Login string `json:"login"`
	} `json:"owner"`
}

// Repos lists what an installation can see.
func (c *Client) Repos(ctx context.Context) ([]Repo, error) {
	var all []Repo
	err := c.paginate(ctx, "/installation/repositories", func(page []byte) error {
		var batch struct {
			Repositories []Repo `json:"repositories"`
		}
		if err := json.Unmarshal(page, &batch); err != nil {
			return err
		}
		all = append(all, batch.Repositories...)
		return nil
	})
	return all, err
}

// Repo fetches one repository.
func (c *Client) Repo(ctx context.Context, owner, repo string) (*Repo, error) {
	var out Repo
	err := c.get(ctx, fmt.Sprintf("/repos/%s/%s", owner, repo), &out)
	return &out, err
}

// HeadSHA is the commit at the tip of a branch.
func (c *Client) HeadSHA(ctx context.Context, owner, repo, branch string) (string, error) {
	var out struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	err := c.get(ctx, fmt.Sprintf("/repos/%s/%s/branches/%s", owner, repo, url.PathEscape(branch)), &out)
	return out.Commit.SHA, err
}

// FileAt reads one file at a ref. A 404 means the file is absent, which for a
// config file is the normal case and not an error.
func (c *Client) FileAt(ctx context.Context, owner, repo, path, ref string) ([]byte, error) {
	var out struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	err := c.get(ctx, fmt.Sprintf("/repos/%s/%s/contents/%s?ref=%s",
		owner, repo, path, url.QueryEscape(ref)), &out)
	if err != nil {
		return nil, err
	}
	if out.Encoding != "base64" {
		return []byte(out.Content), nil
	}
	return base64.StdEncoding.DecodeString(strings.ReplaceAll(out.Content, "\n", ""))
}

// PullRequest is what a review needs to know about one.
type PullRequest struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Files     int    `json:"changed_files"`
	Merged    bool   `json:"merged"`
	MergedAt  string `json:"merged_at"`
	User      struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"user"`
	Head struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"head"`
	Base struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"base"`
}

// Rules is the part of a pull request the rules judge. A bot's description is
// a changelog nobody here wrote, so it is left out.
func (pr *PullRequest) Rules(cfg *config.Resolved) *rules.PR {
	if pr.User.Type == "Bot" {
		return nil
	}
	return &rules.PR{
		Title:     pr.Title,
		Body:      pr.Body,
		Additions: pr.Additions,
		Files:     pr.Files,
		MaxAdded:  cfg.MaxAddedLines,
		MaxFiles:  cfg.MaxChangedFiles,
	}
}

// ParsePullRequest reads a pull request as the API returns it, or a workflow
// event that carries one.
func ParsePullRequest(data []byte) (*PullRequest, error) {
	var doc struct {
		PullRequest
		Event *PullRequest `json:"pull_request"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	pr := &doc.PullRequest
	if doc.Event != nil {
		pr = doc.Event
	}
	if pr.Number == 0 {
		return nil, errors.New("no pull request in it")
	}
	return pr, nil
}

// PullRequest fetches one.
func (c *Client) PullRequest(ctx context.Context, owner, repo string, number int) (*PullRequest, error) {
	var out PullRequest
	err := c.get(ctx, fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, number), &out)
	return &out, err
}

// PullDiff fetches a pull request as a unified diff: one request instead of
// paginating the files API, and the exact bytes the diff parser wants.
func (c *Client) PullDiff(ctx context.Context, owner, repo string, number int) ([]byte, error) {
	data, _, err := c.do(ctx, http.MethodGet,
		fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, number), nil,
		"application/vnd.github.v3.diff")
	return data, err
}

// CommitMessages returns every commit message in a pull request, so prose rules
// can read them too.
func (c *Client) CommitMessages(ctx context.Context, owner, repo string, number int) ([]string, error) {
	var out []string
	err := c.paginate(ctx, fmt.Sprintf("/repos/%s/%s/pulls/%d/commits", owner, repo, number),
		func(page []byte) error {
			var batch []struct {
				SHA    string `json:"sha"`
				Commit struct {
					Message string `json:"message"`
				} `json:"commit"`
			}
			if err := json.Unmarshal(page, &batch); err != nil {
				return err
			}
			for _, c := range batch {
				out = append(out, c.Commit.Message)
			}
			return nil
		})
	return out, err
}

// CheckRun is the verdict SlopCop posts against a commit.
type CheckRun struct {
	Name       string           `json:"name"`
	HeadSHA    string           `json:"head_sha"`
	Status     string           `json:"status"`
	Conclusion string           `json:"conclusion"`
	Output     CheckRunOutput   `json:"output"`
	Actions    []CheckRunAction `json:"actions,omitempty"`
}

// CheckRunOutput is the body of a check run.
type CheckRunOutput struct {
	Title       string       `json:"title"`
	Summary     string       `json:"summary"`
	Annotations []Annotation `json:"annotations,omitempty"`
}

// CheckRunAction is a button on the check run.
type CheckRunAction struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Identifier  string `json:"identifier"`
}

// Annotation puts a finding on the diff.
type Annotation struct {
	Path            string `json:"path"`
	StartLine       int    `json:"start_line"`
	EndLine         int    `json:"end_line"`
	AnnotationLevel string `json:"annotation_level"`
	Title           string `json:"title"`
	Message         string `json:"message"`
	RawDetails      string `json:"raw_details,omitempty"`
}

// CreateCheckRun posts a check run. GitHub caps annotations at fifty per
// request, so the rest go in follow-up updates.
func (c *Client) CreateCheckRun(ctx context.Context, owner, repo string, run CheckRun) error {
	const maxAnnotations = 50
	rest := run.Output.Annotations
	first := rest
	if len(first) > maxAnnotations {
		first = rest[:maxAnnotations]
		rest = rest[maxAnnotations:]
	} else {
		rest = nil
	}
	run.Output.Annotations = first

	var created struct {
		ID int64 `json:"id"`
	}
	if err := c.post(ctx, fmt.Sprintf("/repos/%s/%s/check-runs", owner, repo), run, &created); err != nil {
		return err
	}

	for len(rest) > 0 {
		batch := rest
		if len(batch) > maxAnnotations {
			batch = rest[:maxAnnotations]
			rest = rest[maxAnnotations:]
		} else {
			rest = nil
		}
		update := map[string]any{"output": CheckRunOutput{
			Title:       run.Output.Title,
			Summary:     run.Output.Summary,
			Annotations: batch,
		}}
		if err := c.patch(ctx,
			fmt.Sprintf("/repos/%s/%s/check-runs/%d", owner, repo, created.ID), update, nil); err != nil {
			return err
		}
	}
	return nil
}

// Comment is an issue or pull request comment.
type Comment struct {
	ID   int64  `json:"id"`
	Body string `json:"body"`
	User struct {
		Login string `json:"login"`
	} `json:"user"`
}

// UpsertComment edits SlopCop's own comment when it finds one and posts a new
// one when it does not, so a busy pull request gets one comment rather than one
// per push.
func (c *Client) UpsertComment(ctx context.Context, owner, repo string, number int, marker, body string) error {
	existing, err := c.findComment(ctx, owner, repo, number, marker)
	if err != nil {
		return err
	}
	return c.writeComment(ctx, owner, repo, number, existing, body)
}

// CommentReport keeps the one comment on a pull request current. A clean
// report is only worth saying where an earlier one was not.
func (c *Client) CommentReport(ctx context.Context, owner, repo string, number int, in report.Input) error {
	existing, err := c.findComment(ctx, owner, repo, number, report.Marker)
	if err != nil {
		return err
	}
	if existing == nil && len(in.Findings) == 0 {
		return nil
	}
	return c.writeComment(ctx, owner, repo, number, existing, report.Summary(in))
}

func (c *Client) findComment(ctx context.Context, owner, repo string, number int, marker string) (*Comment, error) {
	var existing *Comment
	err := c.paginate(ctx, fmt.Sprintf("/repos/%s/%s/issues/%d/comments", owner, repo, number),
		func(page []byte) error {
			var batch []Comment
			if err := json.Unmarshal(page, &batch); err != nil {
				return err
			}
			for i := range batch {
				if strings.HasPrefix(batch[i].Body, marker) {
					existing = &batch[i]
				}
			}
			return nil
		})
	return existing, err
}

func (c *Client) writeComment(ctx context.Context, owner, repo string, number int, existing *Comment, body string) error {
	payload := map[string]string{"body": body}
	if existing != nil {
		return c.patch(ctx,
			fmt.Sprintf("/repos/%s/%s/issues/comments/%d", owner, repo, existing.ID), payload, nil)
	}
	return c.post(ctx,
		fmt.Sprintf("/repos/%s/%s/issues/%d/comments", owner, repo, number), payload, nil)
}

// Issue is the standing slop inventory.
type Issue struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	State       string `json:"state"`
	PullRequest *struct {
		URL string `json:"url"`
	} `json:"pull_request,omitempty"`
}

// FindIssue returns the open or closed issue carrying a marker.
func (c *Client) FindIssue(ctx context.Context, owner, repo, label, marker string) (*Issue, error) {
	var found *Issue
	err := c.paginate(ctx, fmt.Sprintf("/repos/%s/%s/issues?state=all&labels=%s", owner, repo, label),
		func(page []byte) error {
			var batch []Issue
			if err := json.Unmarshal(page, &batch); err != nil {
				return err
			}
			for i := range batch {
				if batch[i].PullRequest == nil && strings.Contains(batch[i].Body, marker) {
					found = &batch[i]
				}
			}
			return nil
		})
	return found, err
}

// NewIssue is the body of an issue to open or rewrite.
type NewIssue struct {
	Title string
	Body  string
	Label string
	// State is "open" or "closed", and is only read when updating.
	State string
}

// CreateIssue opens one.
func (c *Client) CreateIssue(ctx context.Context, owner, repo string, issue NewIssue) error {
	return c.post(ctx, fmt.Sprintf("/repos/%s/%s/issues", owner, repo), map[string]any{
		"title": issue.Title, "body": issue.Body, "labels": []string{issue.Label},
	}, nil)
}

// UpdateIssue rewrites one in place and opens or closes it.
func (c *Client) UpdateIssue(ctx context.Context, owner, repo string, number int, issue NewIssue) error {
	return c.patch(ctx, fmt.Sprintf("/repos/%s/%s/issues/%d", owner, repo, number), map[string]any{
		"title": issue.Title, "body": issue.Body, "state": issue.State,
	}, nil)
}

// Label describes the label SlopCop puts on its standing issue.
type LabelSpec struct {
	Name        string
	Colour      string
	Description string
}

// EnsureLabel creates SlopCop's label, treating "already exists" as success.
func (c *Client) EnsureLabel(ctx context.Context, owner, repo string, label LabelSpec) error {
	err := c.post(ctx, fmt.Sprintf("/repos/%s/%s/labels", owner, repo), map[string]any{
		"name": label.Name, "color": label.Colour, "description": label.Description,
	}, nil)
	var ghErr *Error
	if errors.As(err, &ghErr) && ghErr.Status == http.StatusUnprocessableEntity {
		return nil
	}
	return err
}

// React acknowledges a command comment, so somebody who typed /slopcop rescan
// can see it was heard before the scan finishes.
func (c *Client) React(ctx context.Context, owner, repo string, commentID int64, content string) error {
	return c.post(ctx,
		fmt.Sprintf("/repos/%s/%s/issues/comments/%d/reactions", owner, repo, commentID),
		map[string]string{"content": content}, nil)
}

// Tarball downloads a repository at a ref as a gzipped tar. One request for the
// whole tree beats one request per blob by three orders of magnitude on a large
// repository, which is the difference between a scan that runs on every push
// and one that runs nightly.
func (c *Client) Tarball(ctx context.Context, owner, repo, ref string) ([]byte, error) {
	data, _, err := c.do(ctx, http.MethodGet,
		fmt.Sprintf("/repos/%s/%s/tarball/%s", owner, repo, url.PathEscape(ref)), nil,
		"application/vnd.github+json")
	return data, err
}

// RateLimit reports what is left, for the sweep to pace itself.
func (c *Client) RateLimit(ctx context.Context) (remaining int, reset time.Time, err error) {
	var out struct {
		Rate struct {
			Remaining int   `json:"remaining"`
			Reset     int64 `json:"reset"`
		} `json:"rate"`
	}
	if err := c.get(ctx, "/rate_limit", &out); err != nil {
		return 0, time.Time{}, err
	}
	return out.Rate.Remaining, time.Unix(out.Rate.Reset, 0), nil
}
