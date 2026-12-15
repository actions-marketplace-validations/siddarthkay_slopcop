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
