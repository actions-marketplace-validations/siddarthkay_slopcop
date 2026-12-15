package rules

import (
	"bytes"
	"regexp"

	"github.com/siddarthkay/slopcop/internal/finding"
	"github.com/siddarthkay/slopcop/internal/lang"
)

// Code rules run on the code half of a line. Where an external linter covers a
// check properly — errcheck for swallowed errors in Go, no-empty for JavaScript
// — the adapter wins and the native rule is suppressed for that file by the
// engine. These stay because they answer for every language, including the ones
// with no linter worth shelling out to.
var codeRules = []*Rule{
	{
		ID:       "code/debug-logging",
		Severity: finding.Warn,
		Target:   Code,
		Message:  "Debug print left in. Remove it or use the logger.",
		Kinds:    []lang.Kind{lang.KindCode},
		Lits: []string{
			"console.log", "console.debug", "console.dir", "println!", "dbg!",
			"fmt.println", "fmt.printf", "system.out.println", "pprint(", "debugger",
		},
		Pattern: `(?:\bconsole\.(?:log|debug|dir)\s*\(|\bprintln!\s*\(|\bdbg!\s*\(|\bfmt\.Print(?:f|ln)?\s*\(|\bSystem\.out\.println\s*\(|\bpprint\s*\(|^\s*debugger\s*;?\s*$)`,
		Hits:    []string{"console.log('here')", "fmt.Println(x)", "debugger;"},
		Misses:  []string{"log.Info().Msg(\"started\")", "logger.debug({ id })"},
	},
	{
		ID:       "code/emoji-in-log",
		Severity: finding.Warn,
		Target:   Code,
		Message:  "Emoji in a log line. Remove it.",
		Kinds:    []lang.Kind{lang.KindCode},
		Fn: func(c *Ctx) bool {
			if !HasEmoji(c.Text) {
				return false
			}
			return logCallRe.Match(c.Text)
		},
		Hits:   []string{`log.Printf("✅ done")`, `console.error("💥 boom")`},
		Misses: []string{`label = "✅"`},
	},
	{
		ID:       "code/nested-ternary",
		Severity: finding.Warn,
		Target:   Code,
		Message:  "Nested ternary. Use if/else.",
		// Go, Python and Rust have no conditional operator, so this pattern in
		// one of them is a regex or a URL, never a ternary.
		Langs:   []string{"javascript", "typescript", "java", "kotlin", "csharp", "c", "cpp", "php", "swift", "dart", "scala"},
		Lits:    []string{"?"},
		Pattern: `\?[^?:]*\?[^?:]*:[^?:]*:`,
		Hits:    []string{"const x = a ? b ? 1 : 2 : 3"},
		Misses:  []string{"const x = a ? 1 : 2"},
	},
	{
		ID:       "code/any-type",
		Severity: finding.Warn,
		Target:   Code,
		Message:  "`any` defeats the type checker. Name the type.",
		Langs:    []string{"typescript"},
		Lits:     []string{"any"},
		Pattern:  `:\s*any\b|<any>|as any\b|Array<any>|Promise<any>`,
		Hits:     []string{"function f(x: any) {}", "const y = z as any"},
		Misses:   []string{"const anyOf = list.some(f)"},
	},
	{
		ID:       "code/enterprise-naming",
		Severity: finding.Warn,
		Target:   Code,
		Message:  "Stacked abstraction noun. Name it after what it does.",
		Lits: []string{
			"factory", "manager", "helper", "impl", "wrapper", "provider", "service",
			"handler", "strategy", "coordinator", "orchestrator", "processor",
			"builder", "adapter", "delegate", "controller",
		},
		Pattern: `\b(?:Abstract|Base|Generic|Simple|Default)?[A-Z]\w*?(?:Factory|Manager|Helper|Utils?|Impl|Wrapper|Provider|Handler|Strategy|Coordinator|Orchestrator|Processor|Builder|Adapter|Delegate|Controller)(?:Factory|Manager|Helper|Utils?|Impl|Wrapper|Provider|Service|Handler|Delegate)\b`,
		Hits:    []string{"class AbstractRequestHandlerFactory {}", "type UserServiceProviderImpl struct{}"},
		Misses:  []string{"class RequestHandler {}", "type UserService struct{}"},
	},
	{
		ID:       "code/sleep-to-fix-race",
		Severity: finding.Error,
		Target:   Code,
		Message:  "Sleep used as synchronisation. Wait on the condition instead.",
		Kinds:    []lang.Kind{lang.KindCode},
		Lits:     []string{"sleep", "delay(", "settimeout"},
		Fn: func(c *Ctx) bool {
			if !sleepRe.Match(c.Text) {
				return false
			}
			// A sleep next to a comment explaining a rate limit, a backoff or
			// an animation is deliberate. A bare one is a race being papered
			// over.
			for _, n := range []int{-1, 0, 1} {
				if line, ok := c.Rel(n); ok && excusedSleepRe.Match(line.Comment) {
					return false
				}
			}
			return true
		},
		Hits:   []string{"time.Sleep(100 * time.Millisecond)", "await new Promise(r => setTimeout(r, 500))"},
		Misses: []string{"time.Sleep(backoff) // rate limit: the API allows 10 req/s"},
	},
	{
		ID:       "code/empty-catch",
		Severity: finding.Error,
		Target:   Code,
		Message:  "Empty catch. Handle the error or let it propagate.",
		Lits:     []string{"catch", "except", "rescue"},
		Fn: func(c *Ctx) bool {
			t := c.Text
			if emptyCatchInline.Match(t) {
				return true
			}
			if pythonPass.Match(t) {
				return true
			}
			if !catchOpen.Match(t) {
				return false
			}
			return closeBrace.Match(bytes.TrimSpace(c.CodeAt(1)))
		},
		FixtureExt: "js",
		Hits:       []string{"} catch (e) {}", "except Exception: pass"},
		Misses:     []string{"} catch (e) { report(e) }"},
	},
	{
		ID:       "code/log-and-swallow",
		Severity: finding.Error,
		Target:   Code,
		Message:  "Caught, logged, swallowed. Rethrow or handle it.",
		Lits:     []string{"catch"},
		Fn: func(c *Ctx) bool {
			// An empty catch is already reported as one. This rule is about a
			// catch that looks handled and is not.
			if !catchBinding.Match(c.Text) || emptyCatchInline.Match(c.Text) {
				return false
			}
			body := append(append([]byte{}, c.CodeAt(1)...), c.CodeAt(2)...)
			if !logCallRe.Match(body) {
				return false
			}
			return !escapeRe.Match(body)
		},
		FixtureExt: "js",
		Hits:       []string{"} catch (err) {\n  console.error(err)\n}"},
		Misses:     []string{"} catch (err) {\n  console.error(err)\n  throw err\n}"},
	},
	{
		ID:       "code/pointless-rethrow",
		Severity: finding.Warn,
		Target:   Code,
		Message:  "try/catch that only rethrows. Delete the try/catch.",
		Lits:     []string{"catch"},
		Fn: func(c *Ctx) bool {
			m := catchBinding.FindSubmatch(c.Text)
			if m == nil || !bytes.HasSuffix(bytes.TrimSpace(c.Text), []byte("{")) {
				return false
			}
			next := bytes.TrimSpace(c.CodeAt(1))
			want := regexp.QuoteMeta(string(m[1]))
			re := regexp.MustCompile(`^(?:throw|raise)\s+` + want + `\s*;?$`)
			return re.Match(next)
		},
	},
	{
		ID:       "code/broad-except",
		Severity: finding.Warn,
		Target:   Code,
		Message:  "Catching everything hides the bug you have not met yet.",
		Langs:    []string{"python"},
		Lits:     []string{"except"},
		Pattern:  `^\s*except\s*(?:BaseException|Exception)?\s*(?:as\s+\w+\s*)?:`,
		Hits:     []string{"except:", "except Exception as e:"},
		Misses:   []string{"except ValueError:"},
	},
	{
		ID:       "code/stringly-typed-error",
		Severity: finding.Info,
		Target:   Code,
		Message:  "Error compared by message text. Compare the value or the type.",
		Lits:     []string{"error()", ".message ==", "err.error() ==", "str(e) =="},
		Pattern:  `(?i)(?:err\.Error\(\)\s*==|\.message\s*===?\s*['"]|str\(e\)\s*==)`,
		Hits:     []string{`if err.Error() == "not found" {`},
		Misses:   []string{"if errors.Is(err, ErrNotFound) {"},
	},
}

var (
	logCallRe = regexp.MustCompile(
		`(?i)\b(?:console\.(?:log|info|warn|error|debug|trace)|print|printf|println|fmt\.(?:Print|Fprint|Sprint)\w*|log\.\w+|logger\.\w+|logging\.\w+|slog\.\w+|zap\.\w+|System\.out\.print\w*|eprintln!|println!)\s*\(`)
	sleepRe = regexp.MustCompile(
		`(?i)\b(?:time\.Sleep|thread::sleep|Thread\.sleep|usleep|nanosleep|asyncio\.sleep|time\.sleep|setTimeout|delay|sleep)\s*\(`)
	excusedSleepRe = regexp.MustCompile(
		`(?i)\b(?:rate.?limit|backoff|back.off|throttl|poll|retry|debounce|animation|jitter|cool.?down)`)
	emptyCatchInline = regexp.MustCompile(`(?:catch|rescue)\s*(?:\([^)]*\))?\s*\{\s*\}`)
	pythonPass       = regexp.MustCompile(`^\s*except[^:]*:\s*pass\s*$`)
	catchOpen        = regexp.MustCompile(`(?:catch|rescue)\s*(?:\([^)]*\))?\s*\{\s*$`)
	catchBinding     = regexp.MustCompile(`catch\s*\(\s*(\w+)`)
	closeBrace       = regexp.MustCompile(`^\}`)
	escapeRe         = regexp.MustCompile(`\b(?:throw|reject|return|process\.exit|os\.Exit|panic)\b`)
)
