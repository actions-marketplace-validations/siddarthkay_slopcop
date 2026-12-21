package report

import (
	"fmt"
	"html"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/siddarthkay/slopcop/internal/finding"
)

// Inventory is everything the standing issue says: every finding, and enough
// about the scan to trust it, repeat it and compare it with the one before.
type Inventory struct {
	Input
	// RepoURL is the repository's web address, which makes each finding a link
	// to its line at the scanned commit.
	RepoURL string
	RunURL  string
	Version string
	At      time.Time
	// Previous and First are nil when there is nothing comparable to measure
	// against.
	Previous *Snapshot
	First    *Snapshot
	// ToolsChanged says the earlier scans used a different SlopCop or linter
	// set, so the numbers moved for a reason that is not the code.
	ToolsChanged bool
	Offenders    string
	// Limit caps the size in bytes. Zero means no cap.
	Limit int
}

// Snapshot is what an earlier scan counted.
type Snapshot struct {
	At     time.Time
	Counts finding.Counts
}

// How much each severity is spelled out. A cap is met by saying less about the
// least severe findings first.
const (
	linkEveryLine = iota
	linkFilesOnly
	countsOnly
)

const inventoryDate = "2 Jan 2006"

// RenderInventory writes the body of the standing issue. Errors always keep a
// link per line. When the body would pass the limit, warnings and notes give up
// their line links first and their file lists second.
func RenderInventory(inv Inventory) string {
	body := ""
	for detail := linkEveryLine; detail <= countsOnly; detail++ {
		body = inv.render(detail)
		if inv.Limit <= 0 || len(body) <= inv.Limit {
			break
		}
	}
	return body
}

func (inv Inventory) render(detail int) string {
	var b strings.Builder

	if len(inv.Findings) == 0 && inv.Offenders == "" {
		b.WriteString("**Clean.** No findings at the head of the default branch.\n")
	} else {
		files := finding.Files(inv.Findings)
		fmt.Fprintf(&b, "**%s across %d file%s.**\n", Title(inv.Findings), files, plural(files))
	}
	if trend := inv.trend(); trend != "" {
		fmt.Fprintf(&b, "\n%s\n", trend)
	}

	names := displayNames(inv.Findings)
	for _, level := range []struct {
		severity finding.Severity
		heading  string
	}{
		{finding.Error, "Errors"}, {finding.Warn, "Warnings"}, {finding.Info, "Notes"},
	} {
		at := detail
		if level.severity == finding.Error {
			at = linkEveryLine
		}
		inv.section(&b, level.heading, level.severity, at, names)
	}
	if detail != linkEveryLine {
		b.WriteString("\nShortened to fit an issue.")
		if inv.RunURL != "" {
			fmt.Fprintf(&b, " [The run](%s) has every line.", inv.RunURL)
		}
		b.WriteString("\n")
	}

	if inv.Offenders != "" {
		b.WriteString("\n## Merged without fixing\n\n")
		b.WriteString(inv.Offenders)
	}

	b.WriteString("\n---\n")
	for _, n := range inv.Notes {
		// A linter's failure arrives with its whole stack trace.
		first, _, _ := strings.Cut(n, "\n")
		fmt.Fprintf(&b, "%s\n", first)
	}
	b.WriteString(inv.provenance())
	if !inv.Standalone {
		b.WriteString("Comment `/slopcop rescan` to run again. ")
	}
	b.WriteString("Run `slopcop` in a checkout for the same list, and `slopcop explain <rule>` for why a rule exists. " +
		"Disable a rule in `.slopcop.yaml`.\n")
	return b.String()
}

func (inv Inventory) trend() string {
	if inv.ToolsChanged {
		return "SlopCop or its linters changed since the last scan, so these counts start a new comparison."
	}
	if inv.Previous == nil {
		return ""
	}
	now := finding.Tally(inv.Findings)
	line := fmt.Sprintf("Since the last scan on %s: %s.", inv.Previous.At.Format(inventoryDate), delta(inv.Previous.Counts, now))
	if inv.First != nil && !inv.First.At.Equal(inv.Previous.At) {
		line += fmt.Sprintf(" Since the first on %s: %s.", inv.First.At.Format(inventoryDate), delta(inv.First.Counts, now))
	}
	return line
}

func delta(before, now finding.Counts) string {
	var parts []string
	for _, c := range []struct {
		was, is int
		name    string
	}{
		{before.Error, now.Error, "error"}, {before.Warn, now.Warn, "warning"}, {before.Info, now.Info, "note"},
	} {
		if c.was != c.is {
			parts = append(parts, fmt.Sprintf("%ss %d → %d", c.name, c.was, c.is))
		}
	}
	if len(parts) == 0 {
		return "no change"
	}
	return strings.Join(parts, ", ")
}

func (inv Inventory) provenance() string {
	if inv.Commit == "" {
		return ""
	}
	commit := "`" + short(inv.Commit) + "`"
	if inv.RepoURL != "" {
		commit = fmt.Sprintf("[%s](%s/commit/%s)", commit, inv.RepoURL, inv.Commit)
	}
	line := "Scanned " + commit
	if !inv.At.IsZero() {
		line += " on " + inv.At.Format(inventoryDate)
	}
	if inv.Version != "" {
		line += " with SlopCop " + strings.Join(append([]string{inv.Version}, inv.Linters...), ", ")
	}
	if inv.RunURL != "" {
		line += fmt.Sprintf(", in [this run](%s)", inv.RunURL)
	}
	return line + ".\n"
}

func (inv Inventory) section(b *strings.Builder, heading string, severity finding.Severity, detail int, names map[string]string) {
	byRule := map[string][]finding.Finding{}
	for _, f := range inv.Findings {
		if f.Severity == severity {
			byRule[f.RuleID] = append(byRule[f.RuleID], f)
		}
	}
	if len(byRule) == 0 {
		return
	}
	rules := make([]string, 0, len(byRule))
	for id := range byRule {
		rules = append(rules, id)
	}
	sort.Slice(rules, func(i, j int) bool {
		if a, c := len(byRule[rules[i]]), len(byRule[rules[j]]); a != c {
			return a > c
		}
		return rules[i] < rules[j]
	})

	fmt.Fprintf(b, "\n## %s\n\n", heading)
	for _, id := range rules {
		inv.rule(b, id, byRule[id], detail, names)
	}
}

func (inv Inventory) rule(b *strings.Builder, id string, found []finding.Finding, detail int, names map[string]string) {
	message := sharedMessage(found)
	if detail == countsOnly {
		fmt.Fprintf(b, "- `%s` (%d) %s\n", id, len(found), message)
		return
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].Path != found[j].Path {
			return found[i].Path < found[j].Path
		}
		return found[i].Line < found[j].Line
	})
	fmt.Fprintf(b, "<details><summary><code>%s</code> (%d) %s</summary>\n\n", id, len(found), html.EscapeString(message))
	if message == "" {
		inv.eachFinding(b, found, detail, names)
	} else {
		inv.eachFile(b, found, detail, names)
	}
	b.WriteString("\n</details>\n")
}

// eachFinding is for a rule whose findings each say something different.
func (inv Inventory) eachFinding(b *strings.Builder, found []finding.Finding, detail int, names map[string]string) {
	for _, f := range found {
		fmt.Fprintf(b, "- %s:%s %s\n", inv.file(f.Path, names), inv.line(f, detail), f.Message)
	}
}

func (inv Inventory) eachFile(b *strings.Builder, found []finding.Finding, detail int, names map[string]string) {
	for i := 0; i < len(found); {
		path := found[i].Path
		var lines []string
		for ; i < len(found) && found[i].Path == path; i++ {
			if found[i].Line > 0 {
				lines = append(lines, inv.line(found[i], detail))
			}
		}
		fmt.Fprintf(b, "- %s", inv.file(path, names))
		if len(lines) > 0 {
			fmt.Fprintf(b, ": %s", strings.Join(lines, ", "))
		}
		b.WriteString("\n")
	}
}

func (inv Inventory) file(path string, names map[string]string) string {
	if inv.RepoURL == "" || inv.Commit == "" {
		return "`" + path + "`"
	}
	return fmt.Sprintf("[`%s`](%s)", names[path], inv.blob(path))
}

func (inv Inventory) line(f finding.Finding, detail int) string {
	if detail != linkEveryLine || inv.RepoURL == "" || inv.Commit == "" {
		return fmt.Sprint(f.Line)
	}
	return fmt.Sprintf("[%d](%s#L%d)", f.Line, inv.blob(f.Path), f.Line)
}

func (inv Inventory) blob(path string) string {
	segments := strings.Split(path, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	// An abbreviated commit still pins the link, and a body holds a third
	// more findings for it.
	commit := inv.Commit
	if len(commit) > 12 {
		commit = commit[:12]
	}
	return fmt.Sprintf("%s/blob/%s/%s", inv.RepoURL, commit, strings.Join(segments, "/"))
}

func sharedMessage(found []finding.Finding) string {
	for _, f := range found[1:] {
		if f.Message != found[0].Message {
			return ""
		}
	}
	return found[0].Message
}

// displayNames shortens each path to the fewest trailing segments that still
// tell it apart from the others, because a mobile project's paths are mostly
// the same six directories.
func displayNames(found []finding.Finding) map[string]string {
	paths := map[string][]string{}
	for _, f := range found {
		paths[f.Path] = strings.Split(f.Path, "/")
	}
	names := make(map[string]string, len(paths))
	for depth := 1; len(names) < len(paths); depth++ {
		taken := map[string]int{}
		for p, segments := range paths {
			if _, done := names[p]; !done {
				taken[suffix(segments, depth)]++
			}
		}
		for p, segments := range paths {
			if _, done := names[p]; done {
				continue
			}
			if s := suffix(segments, depth); taken[s] == 1 || depth >= len(segments) {
				names[p] = s
			}
		}
	}
	return names
}

func suffix(segments []string, depth int) string {
	if depth > len(segments) {
		depth = len(segments)
	}
	return strings.Join(segments[len(segments)-depth:], "/")
}
