package report

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/siddarthkay/slopcop/internal/finding"
)

var sample = []finding.Finding{
	{RuleID: "comment/repeated", Severity: finding.Warn, Message: "Same explanation as a.go:2, again.", Path: "b.go", Line: 7, Source: "slopcop"},
	{RuleID: "pr/empty-body", Severity: finding.Warn, Message: "Empty description.", Path: finding.PullRequest, Source: "slopcop"},
}

func render(t *testing.T, f Format) string {
	t.Helper()
	var b bytes.Buffer
	if err := Write(&b, f, Input{Findings: sample}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestGitHubAnnotations(t *testing.T) {
	want := "::warning file=b.go,line=7,title=comment/repeated::Same explanation as a.go:2, again.\n" +
		"::warning title=pr/empty-body::Empty description.\n"
	if got := render(t, GitHub); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestSARIFHasOnlyFilesInTheRepository(t *testing.T) {
	if got := render(t, SARIF); strings.Contains(got, finding.PullRequest) || !strings.Contains(got, "b.go") {
		t.Errorf("got:\n%s", got)
	}
}

func TestJSONReadsBack(t *testing.T) {
	in, err := ReadJSON([]byte(render(t, JSON)))
	if err != nil || !reflect.DeepEqual(in.Findings, sample) {
		t.Errorf("got %+v, %v", in.Findings, err)
	}
	if _, err := ReadJSON([]byte(`{}`)); err == nil {
		t.Error("read a report out of an empty object")
	}
}
