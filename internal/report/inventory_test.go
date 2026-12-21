package report

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/siddarthkay/slopcop/internal/finding"
)

func inventory(found ...finding.Finding) Inventory {
	return Inventory{
		Input:   Input{Findings: found, Commit: "0123456789abcdef0123", Standalone: true},
		RepoURL: "https://github.com/o/r",
		RunURL:  "https://github.com/o/r/actions/runs/7",
		Version: "v9",
		At:      time.Date(2026, 12, 21, 6, 0, 0, 0, time.UTC),
	}
}

func at(rule string, sev finding.Severity, path string, line int) finding.Finding {
	return finding.Finding{RuleID: rule, Severity: sev, Message: "Do better.", Path: path, Line: line}
}

func TestInventoryListsAndLinksEveryFinding(t *testing.T) {
	body := RenderInventory(inventory(
		at("code/empty-catch", finding.Error, "app/src/a b.ts", 4),
		at("code/empty-catch", finding.Error, "app/src/a b.ts", 9),
		at("comment/banner", finding.Warn, "lib/index.ts", 2),
		at("comment/banner", finding.Warn, "app/index.ts", 3),
	))
	for _, want := range []string{
		"**2 errors, 2 warnings across 3 files.**",
		"<code>code/empty-catch</code> (2) Do better.",
		"[`a b.ts`](https://github.com/o/r/blob/0123456789ab/app/src/a%20b.ts): " +
			"[4](https://github.com/o/r/blob/0123456789ab/app/src/a%20b.ts#L4), [9](",
		"[`lib/index.ts`](", "[`app/index.ts`](",
		"Scanned [`0123456`](https://github.com/o/r/commit/0123456789abcdef0123) on 21 Dec 2026 with SlopCop v9, " +
			"in [this run](https://github.com/o/r/actions/runs/7).",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
	if strings.Index(body, "## Errors") > strings.Index(body, "## Warnings") {
		t.Error("warnings listed before errors")
	}
}

func TestInventoryShortensWarningsBeforeErrors(t *testing.T) {
	var found []finding.Finding
	for i := 1; i <= 40; i++ {
		found = append(found,
			at("code/empty-catch", finding.Error, fmt.Sprintf("src/e%d.ts", i), i),
			at("comment/banner", finding.Warn, fmt.Sprintf("src/w%d.ts", i), i))
	}
	inv := inventory(found...)
	full := RenderInventory(inv)

	inv.Limit = len(full) - 1
	unlinked := RenderInventory(inv)
	if !strings.Contains(unlinked, "src/e40.ts#L40") || strings.Contains(unlinked, "src/w40.ts#L40") ||
		!strings.Contains(unlinked, "[`w40.ts`](") {
		t.Errorf("want error lines linked and warning files only:\n%s", unlinked)
	}

	inv.Limit = len(unlinked) - 1
	counted := RenderInventory(inv)
	if !strings.Contains(counted, "src/e40.ts#L40") || strings.Contains(counted, "w40.ts") ||
		!strings.Contains(counted, "- `comment/banner` (40)") || !strings.Contains(counted, "has every line") {
		t.Errorf("want warnings as counts and a pointer to the run:\n%s", counted)
	}
}

func TestInventoryTrend(t *testing.T) {
	week := func(n int) time.Time { return time.Date(2026, 12, 7*n, 0, 0, 0, 0, time.UTC) }
	inv := inventory(at("code/empty-catch", finding.Error, "a.ts", 1))
	if body := RenderInventory(inv); strings.Contains(body, "Since") {
		t.Errorf("a first scan has no trend:\n%s", body)
	}

	inv.Previous = &Snapshot{At: week(2), Counts: finding.Counts{Error: 3, Warn: 2}}
	inv.First = &Snapshot{At: week(1), Counts: finding.Counts{Error: 9, Warn: 2}}
	want := "Since the last scan on 14 Dec 2026: errors 3 → 1, warnings 2 → 0. Since the first on 7 Dec 2026: errors 9 → 1, warnings 2 → 0."
	if body := RenderInventory(inv); !strings.Contains(body, want) {
		t.Errorf("missing %q in:\n%s", want, body)
	}

	inv.Previous.Counts, inv.First = finding.Counts{Error: 1}, inv.Previous
	if body := RenderInventory(inv); !strings.Contains(body, "Since the last scan on 14 Dec 2026: no change.\n") {
		t.Errorf("want no change and no second comparison:\n%s", body)
	}

	inv.ToolsChanged = true
	if body := RenderInventory(inv); strings.Contains(body, "Since the last scan") || !strings.Contains(body, "new comparison") {
		t.Errorf("a different linter set is not a trend:\n%s", body)
	}
}

func TestInventoryKeepsEachDifferentMessage(t *testing.T) {
	a, b := at("structure/not-simplest-form", finding.Warn, "a.go", 1), at("structure/not-simplest-form", finding.Warn, "a.go", 5)
	a.Message, b.Message = "Use a switch.", "Delete the braces."
	body := RenderInventory(inventory(a, b))
	if !strings.Contains(body, "#L1) Use a switch.") || !strings.Contains(body, "#L5) Delete the braces.") {
		t.Errorf("got:\n%s", body)
	}
}

func TestInventoryNotesKeepOneLine(t *testing.T) {
	inv := inventory()
	inv.Notes = []string{"adapter failed: eslint: exit status 2\n/home/runner/secret/path/stack.js"}
	if body := RenderInventory(inv); strings.Contains(body, "stack.js") || !strings.Contains(body, "adapter failed: eslint") {
		t.Errorf("got:\n%s", body)
	}
}
