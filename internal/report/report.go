// Package report turns findings into whatever is going to read them: a
// terminal, a CI annotation stream, a code-scanning upload, a pull request
// comment, or another program.
//
// The written formats obey the rules SlopCop enforces. No preamble, no recap,
// no closer, and a capped list, because a report that breaks its own rules is
// an argument against them.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/siddarthkay/slopcop/internal/finding"
)

// Format is an output shape.
type Format string

const (
	Pretty     Format = "pretty"
	JSON       Format = "json"
	SARIF      Format = "sarif"
	GitHub     Format = "github"
	Markdown   Format = "markdown"
	Checkstyle Format = "checkstyle"
	Quiet      Format = "quiet"
)

// Formats is every supported format, for the flag's help text.
func Formats() []string {
	return []string{"pretty", "json", "sarif", "github", "markdown", "checkstyle", "quiet"}
}

// Parse validates a format name.
func Parse(s string) (Format, error) {
	for _, f := range Formats() {
		if f == s {
			return Format(f), nil
		}
	}
	return "", fmt.Errorf("unknown format %q: want one of %s", s, strings.Join(Formats(), ", "))
}

// Input is everything a report may want to say.
type Input struct {
	Findings []finding.Finding
	// Baselined are findings an existing baseline already accepted. They are
	// counted but never listed: the point of a baseline is that nobody has to
	// read them again.
	Baselined []finding.Finding
	Files     int
	Scanned   int
	Duration  string
	Commit    string
	// Notes are lines about the run itself: a skipped adapter, a truncated
	// scan, a cache hit rate.
	Notes []string
	// Failed is whether the run's exit code will be non-zero.
	Failed bool
	// Colour forces ANSI on or off. Nil means decide from the terminal.
	Colour *bool
	// Limit caps how many findings are listed. Zero means every one.
	Limit int
	// Standalone leaves the App's comment commands out of an inventory.
	Standalone bool
	// Linters names the adapters that ran, so a later scan can tell whether
	// its counts are comparable with this one.
	Linters []string
}

// Write renders in the requested format.
func Write(w io.Writer, format Format, in Input) error {
	switch format {
	case JSON:
		return writeJSON(w, in)
	case SARIF:
		return writeSARIF(w, in)
	case GitHub:
		return writeGitHub(w, in)
	case Markdown:
		_, err := io.WriteString(w, Summary(in))
		return err
	case Checkstyle:
		return writeCheckstyle(w, in)
	case Quiet:
		_, err := fmt.Fprintln(w, headline(in))
		return err
	default:
		return writePretty(w, in)
	}
}

// The terminal report.

type painter struct{ on bool }

func (p painter) paint(code, text string) string {
	if !p.on {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func writePretty(w io.Writer, in Input) error {
	p := painter{on: colourEnabled(in.Colour, w)}

	byPath := map[string][]finding.Finding{}
	for _, f := range in.Findings {
		byPath[f.Path] = append(byPath[f.Path], f)
	}
	paths := make([]string, 0, len(byPath))
	for path := range byPath {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	shown := 0
	for _, path := range paths {
		group := byPath[path]
		sort.Slice(group, func(i, j int) bool { return group[i].Line < group[j].Line })

		fmt.Fprintf(w, "\n%s\n", p.paint("4", path))
		for _, f := range group {
			if in.Limit > 0 && shown >= in.Limit {
				fmt.Fprintf(w, "  %s\n", p.paint("2", fmt.Sprintf("… %d more", len(in.Findings)-shown)))
				return tail(w, p, in)
			}
			shown++
			fmt.Fprintf(w, "  %5s  %s  %s %s\n",
				lineNo(f.Line), level(p, f.Severity), f.Message, p.paint("2", origin(f)))
		}
	}
	return tail(w, p, in)
}

func tail(w io.Writer, p painter, in Input) error {
	for _, note := range in.Notes {
		fmt.Fprintf(w, "\n%s", p.paint("2", note))
	}
	if len(in.Notes) > 0 {
		fmt.Fprintln(w)
	}
	fmt.Fprintf(w, "\n%s\n", headline(in))
	return nil
}

func level(p painter, s finding.Severity) string {
	switch s {
	case finding.Error:
		return p.paint("31", "error")
	case finding.Warn:
		return p.paint("33", "warn ")
	default:
		return p.paint("36", "info ")
	}
}

func origin(f finding.Finding) string {
	if f.Source == "" || f.Source == "slopcop" {
		return f.RuleID
	}
	return f.RuleID + " (" + f.Source + ")"
}

func lineNo(n int) string {
	if n <= 0 {
		return "-"
	}
	return fmt.Sprint(n)
}

func headline(in Input) string {
	c := finding.Tally(in.Findings)
	if c.Total() == 0 {
		if len(in.Baselined) > 0 {
			return fmt.Sprintf("Clean. %d finding%s held in the baseline.",
				len(in.Baselined), plural(len(in.Baselined)))
		}
		return "Clean."
	}
	parts := []string{}
	if c.Error > 0 {
		parts = append(parts, fmt.Sprintf("%d error%s", c.Error, plural(c.Error)))
	}
	if c.Warn > 0 {
		parts = append(parts, fmt.Sprintf("%d warning%s", c.Warn, plural(c.Warn)))
	}
	if c.Info > 0 {
		parts = append(parts, fmt.Sprintf("%d note%s", c.Info, plural(c.Info)))
	}
	files := finding.Files(in.Findings)
	line := fmt.Sprintf("%s in %d file%s", strings.Join(parts, ", "), files, plural(files))
	if len(in.Baselined) > 0 {
		line += fmt.Sprintf(" (%d more held in the baseline)", len(in.Baselined))
	}
	return line + "."
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func colourEnabled(force *bool, w io.Writer) bool {
	if force != nil {
		return *force
	}
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// The machine-readable report.

type jsonReport struct {
	Version   string            `json:"version"`
	Commit    string            `json:"commit,omitempty"`
	Counts    finding.Counts    `json:"counts"`
	Files     int               `json:"files"`
	Scanned   int               `json:"scanned"`
	Duration  string            `json:"duration,omitempty"`
	Failed    bool              `json:"failed"`
	Baselined int               `json:"baselined"`
	Notes     []string          `json:"notes,omitempty"`
	Linters   []string          `json:"linters,omitempty"`
	Findings  []finding.Finding `json:"findings"`
	ByRule    []finding.Pair    `json:"byRule,omitempty"`
	ByFile    []finding.Pair    `json:"byFile,omitempty"`
}

func writeJSON(w io.Writer, in Input) error {
	out := jsonReport{
		Version:   "1",
		Commit:    in.Commit,
		Counts:    finding.Tally(in.Findings),
		Files:     finding.Files(in.Findings),
		Scanned:   in.Scanned,
		Duration:  in.Duration,
		Failed:    in.Failed,
		Baselined: len(in.Baselined),
		Notes:     in.Notes,
		Linters:   in.Linters,
		Findings:  in.Findings,
		ByRule:    finding.TallyBy(in.Findings, func(f finding.Finding) string { return f.RuleID }),
		ByFile:    finding.TallyBy(in.Findings, func(f finding.Finding) string { return f.Path }),
	}
	if out.Findings == nil {
		out.Findings = []finding.Finding{}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

// ReadJSON is the way back from writeJSON, for a step that reports on a scan it
// did not run. The baselined findings come back as a count and nothing else.
func ReadJSON(data []byte) (Input, error) {
	var r jsonReport
	if err := json.Unmarshal(data, &r); err != nil {
		return Input{}, err
	}
	if r.Version == "" {
		return Input{}, fmt.Errorf("not a slopcop JSON report")
	}
	return Input{
		Findings:  r.Findings,
		Baselined: make([]finding.Finding, r.Baselined),
		Scanned:   r.Scanned,
		Commit:    r.Commit,
		Notes:     r.Notes,
		Linters:   r.Linters,
		Failed:    r.Failed,
	}, nil
}

// SARIF is what GitHub code scanning ingests. Uploading it puts findings inline
// on the pull request without SlopCop needing write access to anything.
// sarif mirrors the parts of the 2.1.0 schema SlopCop fills in.
type sarifMessage struct {
	Text string `json:"text"`
}

type sarifArtifact struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine   int `json:"startLine,omitempty"`
	StartColumn int `json:"startColumn,omitempty"`
}

type sarifPhysical struct {
	ArtifactLocation sarifArtifact `json:"artifactLocation"`
	Region           *sarifRegion  `json:"region,omitempty"`
}

type sarifLocation struct {
	PhysicalLocation sarifPhysical `json:"physicalLocation"`
}

type sarifRule struct {
	ID                   string       `json:"id"`
	Name                 string       `json:"name"`
	ShortDescription     sarifMessage `json:"shortDescription"`
	DefaultConfiguration struct {
		Level string `json:"level"`
	} `json:"defaultConfiguration"`
}

type sarifResult struct {
	RuleID              string            `json:"ruleId"`
	Level               string            `json:"level"`
	Message             sarifMessage      `json:"message"`
	Locations           []sarifLocation   `json:"locations"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
}

func writeSARIF(w io.Writer, in Input) error {
	rules := map[string]sarifRule{}
	results := make([]sarifResult, 0, len(in.Findings))

	for _, f := range in.Findings {
		// Code scanning rejects a result that is not in a file of the repository.
		if !f.InTree() {
			continue
		}
		if _, known := rules[f.RuleID]; !known {
			rule := sarifRule{
				ID:               f.RuleID,
				Name:             f.RuleID,
				ShortDescription: sarifMessage{Text: f.Message},
			}
			rule.DefaultConfiguration.Level = sarifLevel(f.Severity)
			rules[f.RuleID] = rule
		}
		results = append(results, sarifResultFor(f))
	}

	ordered := make([]sarifRule, 0, len(rules))
	for _, r := range rules {
		ordered = append(ordered, r)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })

	doc := map[string]any{
		"$schema": "https://json.schemastore.org/sarif-2.1.0.json",
		"version": "2.1.0",
		"runs": []any{map[string]any{
			"tool": map[string]any{"driver": map[string]any{
				"name":           "SlopCop",
				"informationUri": "https://github.com/siddarthkay/slopcop",
				"rules":          ordered,
			}},
			"results": results,
		}},
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}

func sarifResultFor(f finding.Finding) sarifResult {
	loc := sarifLocation{PhysicalLocation: sarifPhysical{
		ArtifactLocation: sarifArtifact{URI: f.Path},
	}}
	if f.Line > 0 {
		loc.PhysicalLocation.Region = &sarifRegion{StartLine: f.Line, StartColumn: f.Col}
	}
	return sarifResult{
		RuleID:              f.RuleID,
		Level:               sarifLevel(f.Severity),
		Message:             sarifMessage{Text: f.Message},
		Locations:           []sarifLocation{loc},
		PartialFingerprints: map[string]string{"slopcop/v1": f.Fingerprint()},
	}
}

func sarifLevel(s finding.Severity) string {
	switch s {
	case finding.Error:
		return "error"
	case finding.Warn:
		return "warning"
	default:
		return "note"
	}
}

// writeGitHub emits the annotation syntax GitHub Actions renders inline on the
// diff. It is the zero-setup path: no app, no token, no upload.
func writeGitHub(w io.Writer, in Input) error {
	for _, f := range in.Findings {
		kind := "warning"
		switch f.Severity {
		case finding.Error:
			kind = "error"
		case finding.Info:
			kind = "notice"
		}
		if !f.InTree() {
			fmt.Fprintf(w, "::%s title=%s::%s\n", kind, commandProperty.Replace(f.RuleID), commandMessage.Replace(f.Message))
			continue
		}
		line := f.Line
		if line < 1 {
			line = 1
		}
		fmt.Fprintf(w, "::%s file=%s,line=%d,title=%s::%s\n",
			kind, commandProperty.Replace(f.Path), line, commandProperty.Replace(f.RuleID), commandMessage.Replace(f.Message))
	}
	return nil
}

// GitHub's workflow commands escape a message and a property differently. The
// runner decodes colons and commas in a property only, so escaping them in the
// message would print them as %3A and %2C.
var (
	commandMessage  = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	commandProperty = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
)

// Checkstyle XML is what most CI dashboards and IDE plugins already parse.
func writeCheckstyle(w io.Writer, in Input) error {
	byPath := map[string][]finding.Finding{}
	for _, f := range in.Findings {
		byPath[f.Path] = append(byPath[f.Path], f)
	}
	paths := make([]string, 0, len(byPath))
	for p := range byPath {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	fmt.Fprint(w, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<checkstyle version=\"4.3\">\n")
	for _, path := range paths {
		fmt.Fprintf(w, "  <file name=%s>\n", xmlAttr(path))
		for _, f := range byPath[path] {
			fmt.Fprintf(w, "    <error line=\"%d\" column=\"%d\" severity=%s message=%s source=%s/>\n",
				f.Line, f.Col, xmlAttr(checkstyleSeverity(f.Severity)), xmlAttr(f.Message), xmlAttr(f.RuleID))
		}
		fmt.Fprint(w, "  </file>\n")
	}
	fmt.Fprint(w, "</checkstyle>\n")
	return nil
}

func checkstyleSeverity(s finding.Severity) string {
	switch s {
	case finding.Error:
		return "error"
	case finding.Warn:
		return "warning"
	default:
		return "info"
	}
}

func xmlAttr(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return `"` + r.Replace(s) + `"`
}
