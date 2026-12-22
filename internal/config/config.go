// Package config reads .slopcop.yaml (or .json) and answers the two questions
// the engine asks about every finding: should this rule have run on this path,
// and at what severity.
//
// Every field is optional. A repository with no config file gets defaults that
// are safe to turn on across an organisation without asking anyone first.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/siddarthkay/slopcop/internal/finding"
	"github.com/siddarthkay/slopcop/internal/glob"
)

// Names are the file names looked for in a repository root, in order.
var Names = []string{".slopcop.yaml", ".slopcop.yml", ".slopcop.json"}

// File is the on-disk shape.
type File struct {
	// Disable switches rules off. Entries may be exact ids or globs:
	// "prose/*" turns off every prose rule.
	Disable []string `yaml:"disable" json:"disable"`
	// Severity overrides a rule's default severity.
	Severity map[string]string `yaml:"severity" json:"severity"`
	// Ignore adds path globs to the built-in generated-file list.
	Ignore []string `yaml:"ignore" json:"ignore"`
	// Unignore takes paths back out, for the case where a built-in is wrong.
	Unignore []string `yaml:"unignore" json:"unignore"`

	// FailOn is the lowest severity that fails the run: error, warn, info or
	// never.
	FailOn string `yaml:"failOn" json:"failOn"`
	// MaxAddedLines and MaxChangedFiles bound what one pull request may claim
	// to be reviewable.
	MaxAddedLines   int `yaml:"maxAddedLines" json:"maxAddedLines"`
	MaxChangedFiles int `yaml:"maxChangedFiles" json:"maxChangedFiles"`

	// AIDisclosure is what the repository's contribution policy says about
	// declaring AI assistance: required, allowed or forbidden. It decides how
	// an attribution is reported. Unset means nobody has said, and then a
	// declared trailer is a note and a leftover tool signature a warning.
	AIDisclosure string `yaml:"aiDisclosure" json:"aiDisclosure"`

	// Comment posts the summary comment on a pull request.
	Comment *bool `yaml:"comment" json:"comment"`
	// Scan includes this repository in whole-repo scans and the standing issue.
	Scan *bool `yaml:"scan" json:"scan"`
	// Baseline is the file recording slop that predates SlopCop.
	Baseline string `yaml:"baseline" json:"baseline"`
	// Cache turns the on-disk result cache on or off.
	Cache *bool `yaml:"cache" json:"cache"`
	// MaxFileBytes skips files larger than this. Generated blobs are not worth
	// reading and are never worth reporting on.
	MaxFileBytes int `yaml:"maxFileBytes" json:"maxFileBytes"`

	Adapters Adapters `yaml:"adapters" json:"adapters"`

	// Overrides apply a different policy to a subset of paths. Later entries
	// win over earlier ones.
	Overrides []Override `yaml:"overrides" json:"overrides"`
}

// Adapters configures the external linters.
type Adapters struct {
	// Enabled turns the whole adapter layer on. Defaults to on: an adapter
	// whose tool is not installed is skipped, so this costs nothing when the
	// toolchain is absent.
	Enabled *bool `yaml:"enabled" json:"enabled"`
	// Only, when set, is the exclusive list of adapters to run.
	Only []string `yaml:"only" json:"only"`
	// Disable removes adapters by name.
	Disable []string `yaml:"disable" json:"disable"`
	// Timeout bounds one adapter run over one batch of files.
	Timeout string `yaml:"timeout" json:"timeout"`
	// Toolchain is a directory whose bin/ is searched before PATH, so a repo
	// can pin the linters it is judged by.
	Toolchain string `yaml:"toolchain" json:"toolchain"`
	// Rules maps an external rule id onto a SlopCop severity, and drops the
	// ones set to "off". Without an entry an adapter's own default is used.
	Rules map[string]string `yaml:"rules" json:"rules"`
}

// Override narrows a policy to a set of paths.
type Override struct {
	Paths    []string          `yaml:"paths" json:"paths"`
	Disable  []string          `yaml:"disable" json:"disable"`
	Severity map[string]string `yaml:"severity" json:"severity"`
}

// alwaysIgnored are paths nobody wrote by hand. Reporting on generated output
// teaches people to ignore the report.
var alwaysIgnored = []string{
	"**/node_modules/**", "**/vendor/**", "**/.git/**",
	"**/dist/**", "**/build/**", "**/out/**", "**/target/**",
	"**/generated/**", "**/__generated__/**", "**/.next/**", "**/.nuxt/**",
	"**/__pycache__/**", "**/.venv/**", "**/venv/**", "**/site-packages/**",
	"**/coverage/**", "**/.terraform/**", "**/testdata/fixtures/**",
	"**/*.min.*", "**/*.bundle.js", "**/*.map",
	"**/*.lock", "**/*.sum", "**/*.snap", "**/*.golden",
	"**/*.pb.go", "**/*_pb2.py", "**/*.pb.cc", "**/*.pb.h", "**/*_generated.go",
	"**/*-lock.json", "**/*.lockb", "**/go.sum", "**/Cargo.lock",
	"**/*.svg", "**/*.ico", "**/*.pdf",
}

const (
	// defaultMaxAddedLines is where a change stops being reviewable in one
	// sitting. It is a judgement, not a measurement, and repositories move it.
	defaultMaxAddedLines = 1000
	// defaultMaxFileBytes skips anything larger. A half-megabyte source file is
	// generated, minified or a checked-in blob.
	defaultMaxFileBytes = 512 * 1024
)

// Resolved is the config the engine actually consults.
type Resolved struct {
	File File

	Ignore   *glob.Set
	unignore *glob.Set

	disable  *matcher
	severity map[string]finding.Severity

	overrides []resolvedOverride

	FailOn          finding.Severity
	MaxAddedLines   int
	MaxChangedFiles int
	MaxFileBytes    int
	Comment         bool
	Scan            bool
	Cache           bool
	Baseline        string

	AdaptersEnabled bool
	AdapterOnly     map[string]bool
	AdapterDisable  map[string]bool
	AdapterTimeout  time.Duration
	Toolchain       string
	AdapterRules    map[string]finding.Severity
}

type resolvedOverride struct {
	paths    *glob.Set
	disable  *matcher
	severity map[string]finding.Severity
}

// matcher answers "is this rule id in this list", where entries may be globs.
type matcher struct {
	exact map[string]bool
	globs *glob.Set
}

func newMatcher(entries []string) *matcher {
	m := &matcher{exact: map[string]bool{}}
	var globs []string
	for _, e := range entries {
		if strings.ContainsAny(e, "*?[{") {
			globs = append(globs, e)
			continue
		}
		m.exact[e] = true
	}
	if len(globs) > 0 {
		m.globs = glob.Compile(globs)
	}
	return m
}

func (m *matcher) has(id string) bool {
	if m == nil {
		return false
	}
	return m.exact[id] || m.globs.Match(id)
}

// Default is the config used when a repository has none.
func Default() *Resolved { return MustResolve(File{}) }

// Load reads the first config file present in root. A missing file is not an
// error; a malformed one is, because silently linting with the wrong policy is
// worse than failing loudly.
func Load(root string) (*Resolved, string, error) {
	for _, name := range Names {
		path := filepath.Join(root, name)
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, path, err
		}
		resolved, err := Parse(data, name)
		if err != nil {
			return nil, path, fmt.Errorf("%s: %w", path, err)
		}
		return resolved, path, nil
	}
	return Default(), "", nil
}

// Parse reads config bytes. JSON is valid YAML, but a file named .json is
// parsed as JSON so its error messages point at the right syntax.
func Parse(data []byte, name string) (*Resolved, error) {
	var f File
	var err error
	if strings.HasSuffix(name, ".json") {
		err = json.Unmarshal(data, &f)
	} else {
		err = yaml.Unmarshal(data, &f)
	}
	if err != nil {
		return nil, err
	}
	return Resolve(f)
}

// The rules an AI policy speaks to. A trailer is a declaration somebody made on
// purpose; a signature is what a tool stamped on its output.
const aiTrailerRule = "artifact/ai-disclosure"

var aiSignatureRules = []string{"artifact/ai-attribution", "pr/ai-attribution"}

// applyAIDisclosure turns the repository's stated policy into severities.
// Where declaring assistance is required or allowed, a trailer is what was
// asked for and a tool's own footer is a clumsy way of doing the same thing.
// Where it is forbidden, both are violations. A severity the config sets for
// one of these rules by name still wins: it is the more specific instruction.
func (r *Resolved) applyAIDisclosure(policy string) error {
	var trailer, signature finding.Severity
	switch strings.ToLower(strings.TrimSpace(policy)) {
	case "":
		return nil
	case "required", "allowed":
		trailer, signature = finding.Off, finding.Info
	case "forbidden":
		trailer, signature = finding.Error, finding.Error
	default:
		return fmt.Errorf("aiDisclosure: %q is not required, allowed or forbidden", policy)
	}
	set := func(rule string, sev finding.Severity) {
		if _, chosen := r.severity[rule]; !chosen {
			r.severity[rule] = sev
		}
	}
	set(aiTrailerRule, trailer)
	for _, rule := range aiSignatureRules {
		set(rule, signature)
	}
	return nil
}

// MustResolve panics on an invalid config. Only for defaults and tests.
func MustResolve(f File) *Resolved {
	r, err := Resolve(f)
	if err != nil {
		panic(err)
	}
	return r
}

// Resolve compiles a config file into the form the engine consults.
func Resolve(f File) (*Resolved, error) {
	r := &Resolved{
		File:            f,
		disable:         newMatcher(f.Disable),
		severity:        map[string]finding.Severity{},
		MaxAddedLines:   f.MaxAddedLines,
		MaxChangedFiles: f.MaxChangedFiles,
		MaxFileBytes:    f.MaxFileBytes,
		Comment:         on(f.Comment),
		Scan:            on(f.Scan),
		Cache:           on(f.Cache),
		Baseline:        f.Baseline,
		AdaptersEnabled: on(f.Adapters.Enabled),
		AdapterOnly:     toSet(f.Adapters.Only),
		AdapterDisable:  toSet(f.Adapters.Disable),
		Toolchain:       f.Adapters.Toolchain,
		AdapterRules:    map[string]finding.Severity{},
	}

	// Defaults, applied after the literal so a zero value means "not set"
	// rather than "set to zero".
	if r.Baseline == "" {
		r.Baseline = ".slopcop-baseline.json"
	}
	if r.MaxAddedLines == 0 {
		r.MaxAddedLines = defaultMaxAddedLines
	}
	if r.MaxFileBytes == 0 {
		r.MaxFileBytes = defaultMaxFileBytes
	}

	r.Ignore = glob.Compile(append(append([]string{}, alwaysIgnored...), f.Ignore...))
	if len(f.Unignore) > 0 {
		r.unignore = glob.Compile(f.Unignore)
	}

	var err error
	if r.FailOn, err = parseFailOn(f.FailOn); err != nil {
		return nil, err
	}
	if r.severity, err = parseSeverities(f.Severity); err != nil {
		return nil, err
	}
	if r.AdapterRules, err = parseSeverities(f.Adapters.Rules); err != nil {
		return nil, err
	}
	if err := r.applyAIDisclosure(f.AIDisclosure); err != nil {
		return nil, err
	}

	r.AdapterTimeout = 3 * time.Minute
	if f.Adapters.Timeout != "" {
		if r.AdapterTimeout, err = time.ParseDuration(f.Adapters.Timeout); err != nil {
			return nil, fmt.Errorf("adapters.timeout: %w", err)
		}
	}

	for i, o := range f.Overrides {
		if len(o.Paths) == 0 {
			return nil, fmt.Errorf("overrides[%d]: paths is required", i)
		}
		sev, err := parseSeverities(o.Severity)
		if err != nil {
			return nil, fmt.Errorf("overrides[%d]: %w", i, err)
		}
		r.overrides = append(r.overrides, resolvedOverride{
			paths:    glob.Compile(o.Paths),
			disable:  newMatcher(o.Disable),
			severity: sev,
		})
	}
	return r, nil
}

// Ignored reports whether a path is out of scope.
func (r *Resolved) Ignored(path string) bool {
	if r.unignore.Match(path) {
		return false
	}
	return r.Ignore.Match(path)
}

// Enabled reports whether a rule should run for a path.
func (r *Resolved) Enabled(path, ruleID string) bool {
	if sev, ok := r.lookupSeverity(path, ruleID); ok && sev == finding.Off {
		return false
	}
	// A later override wins, so scan backwards and stop at the first opinion.
	for i := len(r.overrides) - 1; i >= 0; i-- {
		o := r.overrides[i]
		if o.paths.Match(path) && o.disable.has(ruleID) {
			return false
		}
	}
	return !r.disable.has(ruleID)
}

// Severity returns the severity a finding should carry, given the rule's own
// default.
func (r *Resolved) Severity(path, ruleID string, def finding.Severity) finding.Severity {
	if sev, ok := r.lookupSeverity(path, ruleID); ok {
		return sev
	}
	return def
}

// lookupSeverity finds a configured severity for a rule at a path. The second
// value distinguishes "configured as off" from "not configured", which is the
// whole difference between a disabled rule and a rule nobody has an opinion
// about.
func (r *Resolved) lookupSeverity(path, ruleID string) (finding.Severity, bool) {
	for i := len(r.overrides) - 1; i >= 0; i-- {
		o := r.overrides[i]
		if !o.paths.Match(path) {
			continue
		}
		if sev, ok := o.severity[ruleID]; ok {
			return sev, true
		}
	}
	sev, ok := r.severity[ruleID]
	return sev, ok
}

// AdapterEnabled reports whether an adapter should run.
func (r *Resolved) AdapterEnabled(name string) bool {
	if !r.AdaptersEnabled || r.AdapterDisable[name] {
		return false
	}
	if len(r.AdapterOnly) > 0 {
		return r.AdapterOnly[name]
	}
	return true
}

// AdapterSeverity maps an external rule id to a severity, falling back to the
// adapter's own default.
func (r *Resolved) AdapterSeverity(ruleID string, def finding.Severity) finding.Severity {
	if s, ok := r.AdapterRules[ruleID]; ok {
		return s
	}
	return def
}

// Fails reports whether a set of findings should fail the run.
func (r *Resolved) Fails(c finding.Counts) bool {
	switch r.FailOn {
	case finding.Error:
		return c.Error > 0
	case finding.Warn:
		return c.Error+c.Warn > 0
	case finding.Info:
		return c.Total() > 0
	default:
		return false
	}
}

// UnknownRules returns configured ids that name nothing, so a typo in `disable`
// is reported instead of quietly doing nothing.
func (r *Resolved) UnknownRules(known func(string) bool) []string {
	var bad []string
	check := func(ids ...string) {
		for _, id := range ids {
			if strings.ContainsAny(id, "*?[{") || known(id) {
				continue
			}
			bad = append(bad, id)
		}
	}
	check(r.File.Disable...)
	for id := range r.File.Severity {
		check(id)
	}
	for _, o := range r.File.Overrides {
		check(o.Disable...)
		for id := range o.Severity {
			check(id)
		}
	}
	return bad
}

func parseFailOn(s string) (finding.Severity, error) {
	switch strings.ToLower(s) {
	case "":
		return finding.Error, nil
	case "never", "none", "off":
		return finding.Off, nil
	}
	sev, err := finding.ParseSeverity(s)
	if err != nil {
		return finding.Error, fmt.Errorf("failOn: %w", err)
	}
	return sev, nil
}

func parseSeverities(in map[string]string) (map[string]finding.Severity, error) {
	out := make(map[string]finding.Severity, len(in))
	for id, name := range in {
		sev, err := finding.ParseSeverity(name)
		if err != nil {
			return nil, fmt.Errorf("severity[%q]: %w", id, err)
		}
		out[id] = sev
	}
	return out, nil
}

func toSet(list []string) map[string]bool {
	if len(list) == 0 {
		return nil
	}
	m := make(map[string]bool, len(list))
	for _, s := range list {
		m[s] = true
	}
	return m
}

// on reads a tri-state flag. Every switch in this config is on unless the
// repository says otherwise, so an absent field and an explicit true are the
// same answer and only an explicit false turns something off.
func on(v *bool) bool { return v == nil || *v }
