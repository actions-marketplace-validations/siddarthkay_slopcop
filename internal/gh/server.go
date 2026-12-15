package gh

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Server is the GitHub App: a webhook endpoint and a sweep timer.
//
// It holds no state. Everything it needs to remember lives in the standing
// issue's body, so a restart, a redeploy or a second replica all behave the
// same, and there is no database to back up or migrate.
type Server struct {
	App    *App
	Secret string
	Log    *slog.Logger

	// SweepInterval is how often every installed repository is re-inventoried.
	// Zero turns the sweep off.
	SweepInterval time.Duration

	// MaxConcurrent bounds the work in flight, so a push storm queues rather
	// than exhausting the API budget.
	MaxConcurrent int

	sem     chan struct{}
	once    sync.Once
	sweepMu sync.Mutex
}

func (s *Server) init() {
	s.once.Do(func() {
		if s.Log == nil {
			s.Log = slog.Default()
		}
		if s.MaxConcurrent <= 0 {
			s.MaxConcurrent = 4
		}
		s.sem = make(chan struct{}, s.MaxConcurrent)
	})
}

// Handler is the HTTP surface: a health check and the webhook endpoint.
func (s *Server) Handler() http.Handler {
	s.init()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	})
	mux.HandleFunc("POST /api/github/webhooks", s.webhook)
	mux.HandleFunc("POST /", s.webhook)
	return mux
}

// maxBody bounds a webhook payload. GitHub's own limit is 25MB; anything near
// it is not a payload SlopCop should be reading into memory on a whim.
const maxBody = 26 << 20

func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	s.init()

	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody))
	if err != nil {
		http.Error(w, "unreadable body", http.StatusBadRequest)
		return
	}
	if !s.verify(r.Header.Get("X-Hub-Signature-256"), body) {
		// A bad signature is either a misconfigured secret or somebody probing.
		// Neither deserves detail in the response.
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}

	event := r.Header.Get("X-GitHub-Event")
	delivery := r.Header.Get("X-GitHub-Delivery")

	// Answer immediately. GitHub retries on a slow response, and a scan takes
	// longer than its timeout.
	w.WriteHeader(http.StatusAccepted)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()

		s.sem <- struct{}{}
		defer func() { <-s.sem }()

		if err := s.dispatch(ctx, event, body); err != nil {
			s.Log.Error("event failed", "event", event, "delivery", delivery, "error", err)
			return
		}
		s.Log.Info("event handled", "event", event, "delivery", delivery)
	}()
}

// verify checks the HMAC GitHub signs each delivery with. An empty secret is a
// deployment mistake, not a licence to accept anything.
func (s *Server) verify(signature string, body []byte) bool {
	if s.Secret == "" {
		return false
	}
	want, ok := strings.CutPrefix(signature, "sha256=")
	if !ok {
		return false
	}
	mac := hmac.New(sha256.New, []byte(s.Secret))
	mac.Write(body)
	return hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(want))
}

// envelope is the part of every payload SlopCop needs to route on.
type envelope struct {
	Action       string `json:"action"`
	Installation struct {
		ID int64 `json:"id"`
	} `json:"installation"`
	Repository  Repo         `json:"repository"`
	PullRequest *PullRequest `json:"pull_request"`
	CheckRun    *struct {
		Name         string `json:"name"`
		PullRequests []struct {
			Number int `json:"number"`
		} `json:"pull_requests"`
	} `json:"check_run"`
	Comment *struct {
		ID   int64  `json:"id"`
		Body string `json:"body"`
	} `json:"comment"`
	Issue *struct {
		Number int `json:"number"`
	} `json:"issue"`
	Repositories      []Repo `json:"repositories"`
	RepositoriesAdded []Repo `json:"repositories_added"`
}

func (s *Server) dispatch(ctx context.Context, event string, body []byte) error {
	var e envelope
	if err := json.Unmarshal(body, &e); err != nil {
		return err
	}
	client := s.App.InstallationClient(e.Installation.ID)

	switch event {
	case "pull_request":
		return s.onPullRequest(ctx, client, e)
	case "check_run":
		return s.onCheckRun(ctx, client, e)
	case "issue_comment":
		return s.onComment(ctx, client, e)
	case "installation", "installation_repositories":
		return s.onInstall(ctx, client, e)
	default:
		return nil
	}
}

func (s *Server) onPullRequest(ctx context.Context, c *Client, e envelope) error {
	if e.PullRequest == nil {
		return nil
	}
	owner, repo := e.Repository.Owner.Login, e.Repository.Name

	switch e.Action {
	case "opened", "reopened", "synchronize", "edited", "ready_for_review":
		res, err := Review(ctx, c, owner, repo, e.PullRequest)
		if err != nil {
			return err
		}
		return PostReview(ctx, c, owner, repo, e.PullRequest, res)

	case "closed":
		if !e.PullRequest.Merged {
			return nil
		}
		// Merged anyway. Rescan, and if findings were still open, name the
		// author in the inventory. SlopCop does not block anybody; it keeps a
		// record of who decided to ship it.
		_, err := RecordMerge(ctx, c, e.Repository, e.PullRequest)
		return err
	}
	return nil
}

func (s *Server) onCheckRun(ctx context.Context, c *Client, e envelope) error {
	if e.Action != "rerequested" || e.CheckRun == nil || e.CheckRun.Name != CheckName {
		return nil
	}
	if len(e.CheckRun.PullRequests) == 0 {
		return nil
	}
	owner, repo := e.Repository.Owner.Login, e.Repository.Name
	pr, err := c.PullRequest(ctx, owner, repo, e.CheckRun.PullRequests[0].Number)
	if err != nil {
		return err
	}
	res, err := Review(ctx, c, owner, repo, pr)
	if err != nil {
		return err
	}
	return PostReview(ctx, c, owner, repo, pr, res)
}

var rescanCommand = regexp.MustCompile(`(?im)^\s*/slopcop\s+(rescan|review)\s*$`)

func (s *Server) onComment(ctx context.Context, c *Client, e envelope) error {
	if e.Action != "created" || e.Comment == nil {
		return nil
	}
	match := rescanCommand.FindStringSubmatch(e.Comment.Body)
	if match == nil {
		return nil
	}
	owner, repo := e.Repository.Owner.Login, e.Repository.Name

	// Acknowledge before doing the work, so somebody who typed the command can
	// see it was heard.
	_ = c.React(ctx, owner, repo, e.Comment.ID, "eyes")

	if strings.EqualFold(match[1], "review") && e.Issue != nil {
		pr, err := c.PullRequest(ctx, owner, repo, e.Issue.Number)
		if err != nil {
			return err
		}
		res, err := Review(ctx, c, owner, repo, pr)
		if err != nil {
			return err
		}
		return PostReview(ctx, c, owner, repo, pr, res)
	}

	_, err := ReportRepo(ctx, c, e.Repository, ReportOptions{Force: true})
	return err
}

// onInstall inventories a repository as soon as the App can see it, so a team
// finds out what is already there without having to ask.
func (s *Server) onInstall(ctx context.Context, c *Client, e envelope) error {
	added := e.RepositoriesAdded
	if len(added) == 0 {
		added = e.Repositories
	}
	for _, short := range added {
		owner, name := splitFullName(short.FullName)
		if owner == "" {
			continue
		}
		repo, err := c.Repo(ctx, owner, name)
		if err != nil {
			s.Log.Warn("could not read repository", "repo", short.FullName, "error", err)
			continue
		}
		if repo.Archived || repo.Fork || repo.Disabled {
			continue
		}
		if _, err := ReportRepo(ctx, c, *repo, ReportOptions{Force: true}); err != nil {
			s.Log.Warn("could not inventory repository", "repo", repo.FullName, "error", err)
		}
	}
	return nil
}

func splitFullName(full string) (string, string) {
	owner, name, ok := strings.Cut(full, "/")
	if !ok {
		return "", ""
	}
	return owner, name
}

// StartSweeps runs the organisation-wide inventory on a timer. A repository
// whose default branch has not moved costs two API calls and no scan, so this
// stays cheap as the organisation grows.
func (s *Server) StartSweeps(ctx context.Context) {
	s.init()
	if s.SweepInterval <= 0 {
		s.Log.Info("sweep disabled")
		return
	}

	go func() {
		// Wait before the first sweep so a redeploy does not start by hammering
		// the API.
		timer := time.NewTimer(time.Minute)
		defer timer.Stop()
		ticker := time.NewTicker(s.SweepInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			case <-ticker.C:
			}
			s.runSweep(ctx)
		}
	}()
}

func (s *Server) runSweep(ctx context.Context) {
	// A sweep that overruns its interval must not start a second one on top of
	// itself.
	if !s.sweepMu.TryLock() {
		s.Log.Warn("sweep still running, skipping this tick")
		return
	}
	defer s.sweepMu.Unlock()

	start := time.Now()
	result, err := Sweep(ctx, s.App, false, nil)
	if err != nil {
		s.Log.Error("sweep failed", "error", err)
		return
	}
	s.Log.Info("sweep finished",
		"scanned", len(result.Scanned),
		"failed", len(result.Failed),
		"took", time.Since(start).Round(time.Second))
	for _, f := range result.Failed {
		s.Log.Warn("sweep skipped a repository", "repo", f.Repo, "reason", f.Reason)
	}
}

// Describe is what the process prints at startup, so a deployment can be
// checked without reading its config.
func (s *Server) Describe(addr string) string {
	sweep := "off"
	if s.SweepInterval > 0 {
		sweep = s.SweepInterval.String()
	}
	return fmt.Sprintf("listening on %s, app %s, sweep every %s, %d concurrent",
		addr, s.App.ID, sweep, s.MaxConcurrent)
}
