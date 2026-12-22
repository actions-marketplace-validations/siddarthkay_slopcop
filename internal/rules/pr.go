package rules

import (
	"regexp"
	"strings"

	"github.com/siddarthkay/slopcop/internal/finding"
)

// Pull request rules judge the title, the body and the size. A description is
// an instruction to a reviewer: lead with what changed, no preamble, no recap,
// no closer, and a list short enough to read.
var prRules = []*PRRule{
	{
		ID:       "pr/empty-body",
		Severity: finding.Warn,
		Message:  "Empty description. Say what changed and why, in two lines.",
		Fn:       func(p *PR) bool { return len(strings.TrimSpace(p.Body)) < 20 },
	},
	{
		ID:       "pr/unfilled-template",
		Severity: finding.Error,
		Message:  "Template submitted unfilled. Fill it in.",
		Fn: func(p *PR) bool {
			body := strings.TrimSpace(p.Body)
			if len(body) < 20 {
				return false
			}
			var filled []string
			for _, line := range strings.Split(body, "\n") {
				t := strings.TrimSpace(line)
				if t == "" || templateChrome.MatchString(t) {
					continue
				}
				filled = append(filled, t)
			}
			return len(strings.TrimSpace(strings.Join(filled, " "))) < 20
		},
	},
	{
		ID:       "pr/preamble",
		Severity: finding.Error,
		Message:  "Preamble. Lead with what changed.",
		Pattern:  `(?i)\b(?:in this (?:PR|pull request|change|patch)|this (?:PR|pull request|commit) (?:aims|seeks|serves|is intended)|as (?:requested|discussed)|I have (?:made|implemented|added) the following|the following changes (?:have been|were) made|I'?(?:ve| have) gone ahead and)\b`,
		Hits:     []string{"In this PR, I add retry support."},
		Misses:   []string{"Adds retry support to the uploader."},
	},
	{
		ID:       "pr/recap",
		Severity: finding.Error,
		Message:  "Recap section. The body was already the summary.",
		Pattern:  `(?im)^\s*(?:#{1,6}\s*(?:overall|conclusion|summary|in summary|tl;?dr)\b|(?:in (?:summary|conclusion)|to (?:summari[sz]e|recap|wrap up))\b|(?:overall|conclusion)\s*[:.]?\s*$)`,
		Hits:     []string{"## In summary\nThe change is small."},
		Misses:   []string{"Overall latency is unchanged."},
	},
	{
		ID:       "pr/closer",
		Severity: finding.Error,
		Message:  "Closer. Delete it.",
		Pattern:  `(?i)\b(?:hope (?:this|that) helps|let me know if you (?:have|need|want)|feel free to (?:reach out|ask|let)|happy to (?:discuss|adjust|change|iterate)|thanks for (?:reviewing|your time)|any feedback (?:is|would be) (?:welcome|appreciated)|please (?:let me know|review at your))\b`,
		Hits:     []string{"Let me know if you have any questions!"},
	},
	{
		ID: "pr/ai-attribution",
		// The footer a tool appends, as against a trailer somebody wrote. A
		// warning until aiDisclosure says what this repository's policy is.
		Severity: finding.Warn,
		Message:  "AI attribution in the description. Review the diff and take ownership of it.",
		Pattern:  `(?i)(?:generated (?:with|by)\s*\[?(?:claude|chatgpt|copilot|cursor|gemini|codex)|🤖\s*generated)`,
		Hits:     []string{"🤖 Generated with Claude Code"},
		Misses:   []string{"Co-Authored-By: Claude <noreply@anthropic.com>"},
	},
	{
		ID:       "pr/uncapped-list",
		Severity: finding.Warn,
		Message:  "More than 8 bullets. Cap the list or split the change.",
		Fn: func(p *PR) bool {
			n := 0
			for _, line := range strings.Split(p.Body, "\n") {
				if bulletRe.MatchString(line) {
					n++
				}
			}
			return n > 8
		},
	},
	{
		ID:       "pr/wall-of-text",
		Severity: finding.Warn,
		Message:  "Description over 400 words. Cut it to the change and the reason.",
		Fn:       func(p *PR) bool { return len(strings.Fields(p.Body)) > 400 },
	},
	{
		ID:       "pr/vague-title",
		Severity: finding.Warn,
		Message:  "Title says nothing. Name the thing that changed.",
		Fn: func(p *PR) bool {
			return vagueTitleRe.MatchString(strings.TrimSpace(p.Title))
		},
	},
	{
		ID:       "pr/unreviewably-large",
		Severity: finding.Warn,
		Message:  "Too many added lines to review honestly. Split the change.",
		Fn:       func(p *PR) bool { return p.MaxAdded > 0 && p.Additions > p.MaxAdded },
	},
	{
		ID:       "pr/too-many-files",
		Severity: finding.Warn,
		Message:  "Too many files touched to review honestly. Split the change.",
		Fn:       func(p *PR) bool { return p.MaxFiles > 0 && p.Files > p.MaxFiles },
	},
	{
		ID:       "pr/emoji-headings",
		Severity: finding.Warn,
		Message:  "Emoji headings in the description. Use plain headings.",
		Fn: func(p *PR) bool {
			n := 0
			for _, line := range strings.Split(p.Body, "\n") {
				t := strings.TrimSpace(line)
				if strings.HasPrefix(t, "#") && HasEmoji([]byte(t)) {
					n++
				}
			}
			return n >= 2
		},
	},
	{
		ID:       "pr/checklist-theatre",
		Severity: finding.Warn,
		Message:  "Self-graded checklist, all ticked, no evidence. Link the run instead.",
		Fn: func(p *PR) bool {
			ticked := strings.Count(p.Body, "- [x]") + strings.Count(p.Body, "- [X]")
			return ticked >= 5 && !linkRe.MatchString(p.Body)
		},
	},
}

var (
	templateChrome = regexp.MustCompile(`^(?:#{1,6}\s|<!--|-->|- \[[ xX]\]|\||[-*]\s*$|_{3,}|-{3,})`)
	vagueTitleRe   = regexp.MustCompile(`(?i)^(?:update|fix|change|improve|refactor|cleanup|clean up|misc|various|stuff|wip|chore|minor|tweak|patch)\b[\s.:]*$`)
	linkRe         = regexp.MustCompile(`https?://\S+`)
)
