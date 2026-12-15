package main

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseFlagsOnEitherSideOfPositionals(t *testing.T) {
	cases := []struct {
		args       []string
		format     string
		quiet      bool
		positional []string
	}{
		{[]string{"--format", "json", "main"}, "json", false, []string{"main"}},
		{[]string{"main", "--format", "json"}, "json", false, []string{"main"}},
		{[]string{"--quiet", "main", "--format=json"}, "json", true, []string{"main"}},
		{[]string{"a", "--quiet", "b"}, "", true, []string{"a", "b"}},
		{[]string{"--quiet", "--", "--format"}, "", true, []string{"--format"}},
		{nil, "", false, []string{}},
	}
	for _, c := range cases {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		format := fs.String("format", "", "")
		quiet := fs.Bool("quiet", false, "")
		if err := parseFlags(fs, c.args); err != nil {
			t.Fatalf("%v: %v", c.args, err)
		}
		if *format != c.format || *quiet != c.quiet || !reflect.DeepEqual(fs.Args(), c.positional) {
			t.Errorf("%v: got format=%q quiet=%v positional=%v", c.args, *format, *quiet, fs.Args())
		}
	}
}

func TestDiffAgainstAnIdenticalBaseIsClean(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "one"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "two"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	report := filepath.Join(t.TempDir(), "report.json")
	code, err := run(context.Background(), []string{"diff", "HEAD~1", "--root", repo, "--format", "json", "--output", report})
	if err != nil || code != 0 {
		t.Fatalf("got code %d, err %v", code, err)
	}
	data, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Failed bool }
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Failed {
		t.Error("an empty diff failed the run")
	}
}
