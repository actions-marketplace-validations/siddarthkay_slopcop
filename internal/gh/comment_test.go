package gh

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/siddarthkay/slopcop/internal/config"
	"github.com/siddarthkay/slopcop/internal/finding"
	"github.com/siddarthkay/slopcop/internal/report"
)

func TestCommentReportKeepsOneComment(t *testing.T) {
	dirty := report.Input{Findings: []finding.Finding{{RuleID: "code/empty-catch", Severity: finding.Error, Path: "a.ts", Line: 4}}}
	earlier := `[{"id":1,"body":"looks good"},{"id":9,"body":"` + report.Marker + `\nold"}]`
	cases := map[string]struct {
		existing string
		in       report.Input
		want     string
		says     string
	}{
		"first findings":           {"[]", dirty, "POST /repos/o/r/issues/5/comments", "code/empty-catch"},
		"later findings":           {earlier, dirty, "PATCH /repos/o/r/issues/comments/9", "code/empty-catch"},
		"fixed since":              {earlier, report.Input{}, "PATCH /repos/o/r/issues/comments/9", "clean"},
		"nothing to say, ever":     {"[]", report.Input{}, "", ""},
		"somebody else's comments": {`[{"id":1,"body":"looks good"}]`, report.Input{}, "", ""},
	}
	for name, c := range cases {
		var wrote, body string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, c.existing)
				return
			}
			var sent struct{ Body string }
			_ = json.NewDecoder(r.Body).Decode(&sent)
			wrote, body = r.Method+" "+r.URL.Path, sent.Body
			_, _ = io.WriteString(w, "{}")
		}))
		client := NewTokenClient("test")
		client.Base = server.URL
		if err := client.CommentReport(context.Background(), "o", "r", 5, c.in); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		server.Close()
		if wrote != c.want || !strings.Contains(body, c.says) {
			t.Errorf("%s: wrote %q saying %q", name, wrote, body)
		}
	}
}

func TestParsePullRequest(t *testing.T) {
	api := `{"number":5,"title":"t","body":null,"changed_files":3,"user":{"type":"User"}}`
	for name, data := range map[string]string{"api": api, "event": `{"number":5,"pull_request":` + api + `}`} {
		pr, err := ParsePullRequest([]byte(data))
		if err != nil || pr.Title != "t" || pr.Files != 3 {
			t.Errorf("%s: got %+v, %v", name, pr, err)
		}
	}
	if _, err := ParsePullRequest([]byte(`{"ref":"refs/heads/main"}`)); err == nil {
		t.Error("a push event was read as a pull request")
	}
}

func TestABotsDescriptionIsNotJudged(t *testing.T) {
	pr := &PullRequest{Number: 5}
	if pr.Rules(config.Default()) == nil {
		t.Error("a person's description was skipped")
	}
	pr.User.Type = "Bot"
	if pr.Rules(config.Default()) != nil {
		t.Error("a bot's description was judged")
	}
}
