package report

import (
	"fmt"
	"strings"

	"github.com/siddarthkay/slopcop/internal/finding"
)

// Marker identifies SlopCop's own comment so it can be rewritten in place
// rather than posted again on every push.
const Marker = "<!-- slopcop -->"

const listed = 10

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

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
