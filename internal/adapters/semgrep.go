package adapters

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/siddarthkay/slopcop/internal/finding"
)

//go:embed embed/semgrep.yaml
var semgrepRules []byte

// Semgrep is the fallback for the languages that have no adapter of their own.
// It runs SlopCop's own rule pack, never the registry, so it asks the same
// questions as every other adapter and no others, and no source is contacted
// over the network during a scan.
type Semgrep struct{}

func (*Semgrep) Name() string { return "semgrep" }
func (*Semgrep) Bin() string  { return "semgrep" }

// Owns takes the languages nobody else here covers. Go, Python, JavaScript,
// TypeScript and Rust all have a dedicated adapter that reads them better.
func (*Semgrep) Owns(paths []string) []string {
	return filterExt(paths,
		"java", "kt", "kts", "scala", "sc", "cs", "swift",
		"rb", "php", "c", "h", "cc", "cpp", "cxx", "hpp", "hh",
	)
}

func (*Semgrep) Ready(string, []string) (bool, string) { return true, "" }

var semgrepInterest = Interest{
	"slopcop-empty-catch":             {ID: "code/empty-catch", Severity: finding.Error},
	"slopcop-log-and-swallow":         {ID: "code/log-and-swallow", Severity: finding.Error},
	"slopcop-debug-logging":           {ID: "code/debug-logging", Severity: finding.Warn},
	"slopcop-redundant-boolean":       {ID: "structure/redundant-boolean", Severity: finding.Warn},
	"slopcop-if-else-returns-boolean": {ID: "structure/if-else-returns-boolean", Severity: finding.Warn},
	"slopcop-pointless-rethrow":       {ID: "code/pointless-rethrow", Severity: finding.Warn},
	"slopcop-broad-except":            {ID: "code/broad-except", Severity: finding.Warn},
	"slopcop-singleton":               {ID: "structure/singleton", Severity: finding.Warn},
	"slopcop-sleep-to-fix-race":       {ID: "code/sleep-to-fix-race", Severity: finding.Error},
}

type semgrepOutput struct {
	Results []struct {
		CheckID string `json:"check_id"`
		Path    string `json:"path"`
		Start   struct {
			Line int `json:"line"`
			Col  int `json:"col"`
		} `json:"start"`
		Extra struct {
			Message string `json:"message"`
			Lines   string `json:"lines"`
		} `json:"extra"`
	} `json:"results"`
	Errors []semgrepError `json:"errors"`
}

// semgrepError is one entry of the report's error list. Semgrep exits zero
// with a full list of results beside it, so this is the only place a rule that
// failed to load or a file that failed to parse is ever mentioned.
type semgrepError struct {
	Message string `json:"message"`
	Path    string `json:"path"`
}

func (s *Semgrep) Execute(ctx context.Context, r Run) ([]finding.Finding, error) {
	rulesPath, cleanup, err := writeTemp("slopcop-semgrep-*.yaml", semgrepRules)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	args := []string{
		"--json", "--quiet",
		"--config", rulesPath,
		"--metrics", "off", // nothing about this repository leaves the machine
		"--disable-version-check",
		"--no-git-ignore", // SlopCop already decided which paths are in scope
		"--",
	}
	args = append(args, r.Paths...)

	out, err := invoke(ctx, invocation{Dir: r.Root, Bin: r.Bin, Args: args})
	var parsed semgrepOutput
	decodeErr := decodeFirstJSON(out, &parsed)
	if err != nil {
		if decodeErr == nil && len(parsed.Errors) > 0 {
			err = explain(err, parsed.Errors[0].Message)
		}
		return nil, err
	}
	if decodeErr != nil {
		return nil, decodeErr
	}

	wanted := make(map[string]bool, len(r.Paths))
	for _, p := range r.Paths {
		wanted[p] = true
	}

	// An error about one of the files scanned costs that file. Anything else
	// is about a rule or about semgrep itself, and a rule that did not load is
	// a question nobody asked of any file.
	var unread Unread
	for _, e := range parsed.Errors {
		path := relative(r.Root, e.Path)
		if e.Path == "" || !wanted[path] {
			return nil, fmt.Errorf("semgrep reported an error: %s", clip(strings.Join(strings.Fields(e.Message), " ")))
		}
		unread.add(path, e.Message)
	}

	var found []finding.Finding
	for _, res := range parsed.Results {
		id := res.CheckID
		// semgrep namespaces a rule id by the file it came from; the last
		// segment is the id as written.
		for i := len(id) - 1; i >= 0; i-- {
			if id[i] == '.' {
				id = id[i+1:]
				break
			}
		}
		f, ok := emit(semgrepInterest, r.Cfg, s.Name(), sharedRule(id),
			relative(r.Root, res.Path), res.Start.Line, res.Start.Col,
			res.Extra.Message, firstLine(res.Extra.Lines))
		if ok {
			found = append(found, f)
		}
	}
	return found, unread.orNil()
}

// sharedRule drops the language a pack rule is written for, which is the last
// part of its id, leaving the id the interest list is keyed on.
func sharedRule(id string) string {
	if cut := strings.LastIndexByte(id, '-'); cut > 0 {
		return id[:cut]
	}
	return id
}

func firstLine(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			return s[:i]
		}
	}
	return s
}
