package report

import (
	"fmt"
	"strings"

	"github.com/siddarthkay/slopcop/internal/finding"
)

// Marker identifies SlopCop's own comment so it can be rewritten in place
// rather than posted again on every push.
const Marker = "<!-- slopcop -->"

const (
	listed      = 10
	filesListed = 8
	rulesListed = 8
)

// Summary is the pull request comment and the CI job summary. It obeys the
// rules it enforces: it leads with the count, lists at most ten things, and
// stops.
func Summary(in Input) string {
	var b strings.Builder
	b.WriteString(Marker)
	b.WriteString("\n**SlopCop: ")
	b.WriteString(Title(in.Findings))
	b.WriteString(".**\n")

	if len(in.Findings) == 0 {
		if len(in.Baselined) > 0 {
			fmt.Fprintf(&b, "\n%d finding%s held in the baseline. `slopcop debt` lists them.\n",
				len(in.Baselined), plural(len(in.Baselined)))
		}
		return b.String()
	}

	b.WriteString("\nFix:\n")
	for i, f := range in.Findings {
		if i >= listed {
			break
		}
		fmt.Fprintf(&b, "%d. `%s` %s `%s`\n", i+1, f.Location(), f.Message, f.RuleID)
	}
	if rest := len(in.Findings) - listed; rest > 0 {
		fmt.Fprintf(&b, "\n%d more in the check output.\n", rest)
	}

	if len(in.Notes) > 0 {
		b.WriteString("\n")
		for _, n := range in.Notes {
			fmt.Fprintf(&b, "%s\n", n)
		}
	}

	b.WriteString("\nDisable a rule in `.slopcop.yaml` if it is wrong for this repository.\n")
	return b.String()
}

// Title is the one-line verdict, used as a check run's title and a comment's
// first line.
func Title(fs []finding.Finding) string {
	c := finding.Tally(fs)
	if c.Total() == 0 {
		return "clean"
	}
	var parts []string
	if c.Error > 0 {
		parts = append(parts, fmt.Sprintf("%d error%s", c.Error, plural(c.Error)))
	}
	if c.Warn > 0 {
		parts = append(parts, fmt.Sprintf("%d warning%s", c.Warn, plural(c.Warn)))
	}
	if c.Info > 0 {
		parts = append(parts, fmt.Sprintf("%d note%s", c.Info, plural(c.Info)))
	}
	return strings.Join(parts, ", ")
}

// Inventory is the body of the standing issue: what is already in the repo,
// grouped so a team can pick somewhere to start.
func Inventory(in Input, offenders string) string {
	var b strings.Builder

	if len(in.Findings) == 0 && offenders == "" {
		b.WriteString("**Clean.** No findings at the head of the default branch.\n")
		return b.String()
	}

	fmt.Fprintf(&b, "**%s across %d file%s.**\n",
		Title(in.Findings), finding.Files(in.Findings), plural(finding.Files(in.Findings)))

	if len(in.Findings) > 0 {
		b.WriteString("\nFix first:\n")
		for i, f := range in.Findings {
			if i >= listed {
				break
			}
			fmt.Fprintf(&b, "%d. `%s` %s `%s`\n", i+1, f.Location(), f.Message, f.RuleID)
		}

		b.WriteString("\n")
		b.WriteString(table("File", finding.TallyBy(in.Findings, func(f finding.Finding) string { return f.Path }), filesListed))
		b.WriteString("\n")
		b.WriteString(table("Rule", finding.TallyBy(in.Findings, func(f finding.Finding) string { return f.RuleID }), rulesListed))
	}

	if offenders != "" {
		b.WriteString("\n## Merged without fixing\n\n")
		b.WriteString(offenders)
	}

	b.WriteString("\n---\n")
	for _, n := range in.Notes {
		fmt.Fprintf(&b, "%s\n", n)
	}
	if in.Commit != "" {
		fmt.Fprintf(&b, "Scanned `%s`.\n", short(in.Commit))
	}
	if !in.Standalone {
		b.WriteString("Comment `/slopcop rescan` to run again. ")
	}
	b.WriteString("Disable a rule in `.slopcop.yaml`.\n")
	return b.String()
}

func table(heading string, rows []finding.Pair, limit int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "| %s | Count |\n|---|---|\n", heading)
	for i, row := range rows {
		if i >= limit {
			fmt.Fprintf(&b, "| %d more | |\n", len(rows)-limit)
			break
		}
		fmt.Fprintf(&b, "| `%s` | %d |\n", row.Name, row.Count)
	}
	return b.String()
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
