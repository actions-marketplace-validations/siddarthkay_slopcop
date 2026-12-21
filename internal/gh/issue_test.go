package gh

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/siddarthkay/slopcop/internal/finding"
	"github.com/siddarthkay/slopcop/internal/version"
)

type fakeGitHub struct {
	existing string
	writes   []string
	issue    map[string]any
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" "+r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/issues") {
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &f.issue)
		}
		_, _ = w.Write([]byte("{}"))
		return
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/issues"):
		_, _ = w.Write([]byte("[" + f.existing + "]"))
	case strings.Contains(r.URL.Path, "/branches/"):
		_, _ = w.Write([]byte(`{"commit":{"sha":"abc1234567"}}`))
	case strings.Contains(r.URL.Path, "/tarball/"):
		gz := gzip.NewWriter(w)
		tw := tar.NewWriter(gz)
		src := "try {\n  go()\n} catch {}\n"
		_ = tw.WriteHeader(&tar.Header{Name: "o-r-abc/a.js", Mode: 0o644, Size: int64(len(src)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(src))
		_ = tw.Close()
		_ = gz.Close()
	default:
		http.NotFound(w, r)
	}
}

func runReport(t *testing.T, fake *fakeGitHub, o ReportOptions) *fakeGitHub {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	client := NewTokenClient("test")
	client.Base = server.URL
	repo := Repo{Name: "r", DefaultBranch: "main"}
	repo.Owner.Login = "o"
	if _, err := ReportRepo(context.Background(), client, repo, o); err != nil {
		t.Fatal(err)
	}
	return fake
}

func TestInventoryPreviewWritesNothingToGitHub(t *testing.T) {
	var body bytes.Buffer
	fake := runReport(t, &fakeGitHub{}, ReportOptions{Preview: &body, Standalone: true})
	if len(fake.writes) != 0 {
		t.Errorf("a preview wrote to GitHub: %v", fake.writes)
	}
	if !strings.Contains(body.String(), "code/empty-catch") {
		t.Errorf("finding missing from preview:\n%s", body.String())
	}
	if strings.Contains(body.String(), "/slopcop rescan") {
		t.Error("offered an App command with no App listening")
	}
}

func TestInventoryOpensOneIssue(t *testing.T) {
	fake := runReport(t, &fakeGitHub{}, ReportOptions{Standalone: true})
	opened := 0
	for _, w := range fake.writes {
		if w == "POST /repos/o/r/issues" {
			opened++
		}
	}
	if opened != 1 || fake.issue["title"] != IssueTitle {
		t.Errorf("opened %d issues, title %v", opened, fake.issue["title"])
	}
}

func TestInventoryRewritesTheExistingIssue(t *testing.T) {
	fake := runReport(t, &fakeGitHub{
		existing: `{"number":7,"body":"<!-- slopcop:state {} -->"}`,
	}, ReportOptions{Force: true, Standalone: true})
	last := fake.writes[len(fake.writes)-1]
	if last != "PATCH /repos/o/r/issues/7" || fake.issue != nil {
		t.Errorf("want issue 7 rewritten and none opened, got %v", fake.writes)
	}
}

func TestInventoryFromACheckoutScanSkipsTheAPIScan(t *testing.T) {
	var body bytes.Buffer
	fake := runReport(t, &fakeGitHub{}, ReportOptions{Preview: &body, Standalone: true, Scanned: &Result{
		Commit:   "feedfacefeedface",
		Linters:  []string{"eslint"},
		Findings: []finding.Finding{{RuleID: "shape/long-function", Severity: finding.Warn, Message: "Split it.", Path: "a.ts", Line: 3, Source: "eslint"}},
	}})
	if len(fake.writes) != 0 {
		t.Errorf("a preview wrote to GitHub: %v", fake.writes)
	}
	got := body.String()
	if !strings.Contains(got, "shape/long-function") || strings.Contains(got, "code/empty-catch") {
		t.Errorf("want the checkout's findings and not the tarball's:\n%s", got)
	}
	state := ReadState(got)
	if state == nil || state.SHA != "feedfacefeedface" || !strings.HasSuffix(state.Tools, " eslint") {
		t.Errorf("state: %+v", state)
	}
}

func TestInventoryComparesOnlyLikeWithLike(t *testing.T) {
	scan := func(existingTools string) string {
		state := `{"sha":"old","scannedAt":"2026-12-14T06:00:00Z","counts":{"error":5,"warn":0,"info":0},"tools":"` + existingTools + `"}`
		issue, _ := json.Marshal(map[string]any{"number": 7, "body": "<!-- slopcop:state " + state + " -->"})
		var body bytes.Buffer
		runReport(t, &fakeGitHub{existing: string(issue)}, ReportOptions{Force: true, Preview: &body, Standalone: true})
		return body.String()
	}
	if got := scan(version.Version); !strings.Contains(got, "Since the last scan on 14 Dec 2026: errors 5 → 1.") {
		t.Errorf("same tools should show a trend:\n%s", got)
	}
	got := scan("v0.0.1 eslint")
	if strings.Contains(got, "Since the last scan") || !strings.Contains(got, "new comparison") {
		t.Errorf("different tools should not:\n%s", got)
	}
	if state := ReadState(got); state.First == nil || state.First.Counts.Error != 1 {
		t.Errorf("the comparison should restart from this scan: %+v", state.First)
	}
}
