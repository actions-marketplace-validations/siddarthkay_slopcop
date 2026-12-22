# SlopCop

![SlopCop, a stern robot in a police cap, next to a citation listing the slop it found](https://raw.githubusercontent.com/siddarthkay/slopcop/master/assets/banner.png)

Fails the check when a change ships unreviewed AI slop.

No model calls. Every verdict is a regex, a line count, or a real parser's
answer, so it is the same today and next year, costs nothing, and can be argued
with.

```
$ slopcop
src/upload.ts
     42  error  Placeholder left in. Implement it or delete it. artifact/placeholder
     58  error  Empty catch. Handle the error or let it propagate. code/empty-catch
     91  warn   Comment restates the next line. Delete it. comment/redundant
    140  warn   Function is too hard to hold in your head. Split it. shape/complex-function (golangci-lint)

2 errors, 2 warnings in 1 file.
```

## What it looks for

| Scope | What it catches |
|---|---|
| `artifact/*` | The conversation left in the file: pasted assistant scaffolding, placeholders, AI attribution, filler copy, fabricated keys |
| `prose/*` | Writing tells in comments, markdown, descriptions and commit messages: binary contrast, throat-clearing, weasel attribution, inflated verbs |
| `comment/*` | Comments that earn nothing: restating the next line, the same explanation twice in one change, section labels, banners, commented-out code, unowned TODOs |
| `code/*` | Errors thrown away, debug prints, sleeps standing in for synchronisation |
| `structure/*`, `shape/*` | Whether the code is in its simplest form, and whether one function is too much to hold in your head |
| `density/*` | Slop that is a rate rather than a line: em dashes everywhere, bold scattered through, more comment than code, in one file or across a change |
| `pr/*` | The description and the size: no preamble, no recap, no closer, capped lists |

`slopcop rules` prints every one. `slopcop explain <id>` prints why it exists,
with the examples the test suite runs against it.

## Structure is delegated, slop is not

A regex over one line is the right tool for "is this comment noise" and the
wrong one for "is this function too complex to review". So SlopCop hands the
structural questions to whichever linter already answers them with a syntax
tree, and keeps the ones nobody else asks.

| Language | Structure from | Always available |
|---|---|---|
| Go | `golangci-lint`, plus a native `go/ast` pass | yes, the parser is in the standard library |
| Python | `ruff` | falls back to native rules |
| JavaScript, TypeScript | `eslint` with `sonarjs` and `unicorn` | falls back to native rules |
| Rust | `cargo clippy` | falls back to native rules |
| Java, Kotlin, Swift, C, C++, C#, Ruby, PHP | `semgrep`, with SlopCop's own rule pack | falls back to native rules |
| Nim, and everything else | native rules only | yes |

Three things make this safe to turn on across an organisation.

**A missing linter is never an error.** It is a skipped adapter and a line in
`slopcop doctor`. A developer's laptop with nothing installed and a CI container
with the full pinned toolchain both work; the laptop is just less precise about
structure.

**An adapter runs SlopCop's configuration, not the repository's.** A repo that
switched `ERA001` off for its own linting has not thereby decided that
commented-out code is fine. Only the rule ids SlopCop asked for survive, so
installing it does not mean adopting somebody else's entire style guide.

**One finding per problem.** When an adapter has read a file with a real parser,
the native rule that guesses at the same thing is dropped for that file. The
finding reads the same either way — `shape/complex-function` is one id whether
`gocognit`, `ruff` or `sonarjs` noticed — so a policy is written once and covers
every language.

## Speed

A scan is bounded by disk, not by rules. Each line is lowercased once into a
reused buffer and run through one Aho-Corasick pass over every rule's required
literals; only the handful of regexes whose literals were present are run for
real. Config is consulted once per file, never per line. Files are read on one
worker per core, each appending to its own slice so there is no lock in the hot
loop. Results are cached by content hash, which survives the fresh checkout CI
always does.

Measured on a 2024 laptop, eight cores, native rules only:

| Repository | Files | Cold | Cached |
|---|---|---|---|
| status-mobile | 5,365 | 0.49s | 0.33s |
| status-desktop | 9,535 | 0.84s | 0.54s |

The external linters are slower than everything above put together, so they run
concurrently with the native pass rather than after it. Wall clock is the
slowest single linter, not the sum.

## Install

```bash
go install github.com/siddarthkay/slopcop/cmd/slopcop@latest
```

Every [release](https://github.com/siddarthkay/slopcop/releases) also carries
binaries for Linux, macOS and Windows, and the container images are at
`ghcr.io/siddarthkay/slopcop`.

## Run it locally

```bash
slopcop                      # scan the repository you are standing in
slopcop ../some-checkout     # scan another one
slopcop diff main            # only what this branch added
git diff | slopcop diff      # a diff on stdin, for a pre-push hook
slopcop review 4821          # a pull request, through the API
slopcop inventory            # preview one issue listing what is already there
slopcop inventory --post     # open that issue, or update it in place
slopcop rules                # every rule with its severity
slopcop explain prose/emoji  # one rule, with worked examples
slopcop doctor               # what is installed and what that means
```

Exit status is 0 when clean, 1 when the run fails its threshold, 2 on a usage or
environment error. `--format` takes `pretty`, `json`, `sarif`, `github`,
`markdown`, `checkstyle` or `quiet`.

Local scans ask git for the file list, so `.gitignore` is honoured for free, and
fall back to a parallel directory walk outside a repository.

## Run it in CI

Save this as `.github/workflows/slopcop.yml`:

```yaml
name: slopcop
on: pull_request

permissions:
  contents: read

jobs:
  slopcop:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        with: { fetch-depth: 0 }
      - uses: siddarthkay/slopcop@v1
```

It judges only what the pull request added, plus its title and description.
Findings land as inline annotations on the diff. On a push it judges the last
commit.

Annotations are easy to miss: they show next to the line, and a warning leaves
the check green. To get one comment on the pull request as well, rewritten in
place on every push:

```yaml
permissions:
  contents: read
  pull-requests: write

# ...
      - uses: siddarthkay/slopcop@v1
        with: { comment: true }
```

A pull request from a fork gets a read-only token, so it keeps the annotations
and goes without the comment.

| Input | Default | |
|---|---|---|
| `mode` | `diff` | `diff` for what the change added, `scan` for the whole repository, `inventory` for [one standing issue](#keep-an-issue-for-what-is-already-there) |
| `base` | the pull request base | Ref to diff against |
| `path` | `.` | Where the repository is checked out, when that is not the workspace root |
| `format` | `github` | Any `--format` value |
| `output` | | Also write the report to this file |
| `fail-on` | from the config | `error`, `warn`, `info` or `never` |
| `adapters` | `true` | `false` for native rules only |
| `baseline` | `true` | `false` to judge what `.slopcop-baseline.json` already accepted |
| `linters` | | Linters to install first: any of `eslint`, `golangci-lint`, `ruff` and `semgrep`, or `all` |
| `comment` | `false` | Keep one comment with the findings on the pull request |
| `summary` | `true` | Write the report to the job summary |
| `version` | `latest` | Release tag to install, or `source` to build the ref in `uses:` |
| `token` | the job's token | Reads the pull request, comments, and updates the inventory. Never passed to a linter |
| `args` | | Extra flags, passed through |

The outputs are `findings`, `errors` and `failed`. `inventory` sets none of them.

### Linters

By default the action installs SlopCop alone, and an adapter runs only when its
linter is already on the runner. `linters` installs the pinned ones, with the
configuration and plugins SlopCop needs:

```yaml
- uses: siddarthkay/slopcop@v1
  with: { linters: eslint golangci-lint semgrep }
```

Installing `eslint` yourself is not enough, because SlopCop brings its own rules
and plugins. They need Node 22.13 or newer on the runner, and the install stops
with that message on an older one. `golangci-lint` needs Go on the runner, and it
lints every module a change touches, wherever its `go.mod` is. Windows runners
are not supported.

`@v1` moves with each release. To pin a build, pin both halves:

```yaml
- uses: siddarthkay/slopcop@v1.0.0
  with: { version: v1.0.0 }
```

For GitHub code scanning instead of annotations, upload SARIF. The job needs
`security-events: write`.

```yaml
- uses: siddarthkay/slopcop@v1
  with:
    format: sarif
    output: slopcop.sarif
    fail-on: never
- uses: github/codeql-action/upload-sarif@v4
  with: { sarif_file: slopcop.sarif }
```

### Keep an issue for what is already there

`inventory` keeps a single issue listing every finding on the default branch,
grouped by rule and linked to its line. Each run rewrites that issue in place,
says what changed since the last one, closes it when the repository comes
clean, and reopens it if slop returns.

```yaml
name: slopcop inventory
on:
  schedule:
    - cron: '0 6 * * 1'
  workflow_dispatch:

permissions:
  contents: read
  issues: write

jobs:
  inventory:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - uses: siddarthkay/slopcop@v1
        with:
          mode: inventory
          linters: all
```

With a checkout it runs the same scan a pull request gets, so use the same
`linters` in both and the two agree. Without one it reads the repository
through the API, with the native rules only. The run's summary page has the
full list, for the day an issue is too small to hold it.

`slopcop inventory` prints the issue from a terminal without posting it.

## Install it as a GitHub App

The App reviews every pull request in an organisation and keeps a standing
inventory of what is already there.

**On a pull request** it judges added lines only, and never comments on code you
did not touch. You get a `SlopCop` check run with inline annotations and one
summary comment, rewritten in place on every push.

**On the repository** it scans the default branch and keeps a single open issue
listing the slop already in the tree. The issue is rewritten in place, closed
when the repo comes clean, and reopened if slop returns.

Merging a pull request while its findings are still open puts your name in that
issue. SlopCop blocks nobody; it records who decided to ship it, and the
inventory reflects what landed rather than what was promised.

```bash
# 1. Create the app from app.yml:
#    https://github.com/settings/apps/new?state=slopcop
# 2. Generate a private key, note the app id, set a webhook secret.
# 3. Deploy and point the webhook at https://<host>/api/github/webhooks
docker run -p 3000:3000 \
  -e APP_ID=... -e PRIVATE_KEY="$(cat key.pem)" -e WEBHOOK_SECRET=... \
  ghcr.io/siddarthkay/slopcop:full serve
```

Every repository gets inventoried as it is added. After that the sweep runs
every `SWEEP_INTERVAL` (24h by default; `0` turns it off). A repository whose
default branch has not moved costs two API calls and no scan, so the sweep stays
cheap as the organisation grows. Anyone can force a rescan by commenting
`/slopcop rescan` on any issue or pull request.

The App keeps no database. The issue body carries a JSON marker holding the last
scanned commit and the offender ledger, so a scan is idempotent and the history
survives a redeploy.

A whole repository is downloaded as one tarball rather than one blob request per
file, which is the difference between a scan that can run on every push and one
that runs nightly.

## Adopting it on a repository that is already full of slop

Do not turn it on and watch a thousand findings appear for code nobody has
touched this decade.

```bash
slopcop baseline    # record what is there today
git add .slopcop-baseline.json && git commit
```

From then on only new slop fails the check. The old slop is still visible:
`slopcop debt` lists it by rule and by file, and the standing issue keeps it in
front of the team. Entries are fingerprinted on content rather than position, so
inserting a hundred lines above a known finding does not resurrect it, and
reformatting a file does not either — but editing the line does, because that
was a decision somebody made.

`slopcop baseline` again after a cleanup shrinks the file. `slopcop debt` says
how many entries no longer match anything.

## Configure

Drop `.slopcop.yaml` in the repository root. `slopcop init` writes a starter.
Every field is optional.

```yaml
# Rules to switch off, with the reason in a comment above each one.
disable:
  - code/debug-logging   # this is a CLI; printing to stdout is the point

# Change a rule's severity rather than switching it off.
severity:
  prose/hedging: info

ignore: ["docs/vendor/**"]
failOn: error            # error, warn, info or never

# What the contribution policy says about declaring AI assistance: required,
# allowed or forbidden. Forbidden makes an attribution an error. Required or
# allowed accepts a Co-Authored-By or Assisted-by trailer and notes a tool's
# own footer. Left out, a trailer is a note and a footer is a warning.
aiDisclosure: required
maxAddedLines: 1000

# A different policy for part of the tree. Later entries win.
overrides:
  - paths: ["**/*_test.go"]
    disable: ["comment/redundant", "shape/long-function"]

adapters:
  enabled: true
  disable: [clippy]      # clippy has to compile the crate to answer
  timeout: 3m
```

A rule id that names nothing is an error rather than a line that quietly does
nothing, so a typo in `disable` is caught the first time it is run.

A rule that is wrong for your repository should be switched off with the reason
written down. That beats ignoring a red check every day. This repository needs
three exemptions, all in [`.slopcop.yaml`](.slopcop.yaml), the largest being
that the rule definitions contain the slop patterns as literal strings and every
rule therefore matches its own definition.

## The toolchain

The linters are pinned, because the verdict on a repository should depend on the
code and not on which version of `golangci-lint` happened to be on the runner.

```bash
nix develop                    # everything, including eslint and its plugins
nix build .#toolchain          # just the linters
docker build --target full .   # the same set, in an image
```

At run time SlopCop looks in `$SLOPCOP_TOOLCHAIN/bin` first, then `PATH`, then
gives up on that adapter and says so. `slopcop doctor` prints what it found.

Two images are built. `slim` is the binary and nothing else, about 20MB, and is
enough for prose, comments, artifacts and Go. `full` pins every linter and is
what CI and the App deployment should use.

## Add a rule

Append to the right file in `internal/rules/`. A rule needs an id, a severity,
the sentence shown to the author, and either a pattern or a predicate over a
line and its neighbours.

```go
{
    ID:       "prose/emoji",
    Severity: finding.Warn,
    Target:   Prose,
    Message:  "Emoji in prose. Remove it.",
    Lits:     []string{"..."},   // the prefilter: what must be present
    Pattern:  `...`,
    Hits:     []string{"Ship it 🚀"},
    Misses:   []string{"Ship it."},
}
```

`Hits` and `Misses` are run by the test suite, so a rule and its examples cannot
drift apart, and `slopcop explain` prints them. The suite also checks that a
rule's literals cannot hide a match from the regex behind them — get the
prefilter wrong and the rule silently stops firing, which is the one failure
mode this design has.

Test it against real repositories before merging. A noisy rule gets the whole
check ignored, which costs more than the rule ever saved.

## Layout

```
cmd/slopcop/          the CLI
internal/rules/       the rules, as data, with their own fixtures
internal/engine/      the parallel runner and the hot loop
internal/prefilter/   Aho-Corasick over every rule's required literals
internal/source/      lines classified into code, comment and prose
internal/goast/       Go read with the standard library's parser
internal/adapters/    golangci-lint, ruff, eslint, clippy, semgrep
internal/baseline/    what a repository has agreed to owe
internal/gh/          the GitHub App: webhooks, checks, the standing issue
internal/report/      pretty, json, sarif, github, markdown, checkstyle
```

SlopCop runs on itself in CI, with the adapters on, and is clean.

## Support the project

If this is useful to you, a GitHub star is the signal I watch to decide what's
worth continuing. Sponsorships let me spend time on SlopCop instead of billable
client work.

- [Star on GitHub](https://github.com/siddarthkay/slopcop)
- [Sponsor on GitHub](https://github.com/sponsors/siddarthkay)

## Licence

MIT.
