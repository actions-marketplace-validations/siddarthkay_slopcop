package adapters

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/siddarthkay/slopcop/internal/config"
)

// golangci-lint v1 exits on any flag it does not know, so a v2-only flag
// leaking into the fallback loses every finding.
func TestGolangCIFallsBackToV1(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in linter is a shell script")
	}
	dir := t.TempDir()
	module := filepath.Join(dir, "backend")
	if err := os.Mkdir(module, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(module, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "golangci-lint")
	script := `#!/bin/sh
for arg in "$@"; do
  case "$arg" in
    --output.json.path|--path-mode) echo "unknown flag: $arg" >&2; exit 3 ;;
  esac
done
echo '{"Issues":[{"FromLinter":"funlen","Text":"too long","Pos":{"Filename":"main.go","Line":3,"Column":1}}]}'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	found, err := (&GolangCI{}).Execute(context.Background(), Run{
		Root: dir, Bin: bin, Paths: []string{"backend/main.go"}, Cfg: config.Default(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].RuleID != "shape/long-function" || found[0].Path != "backend/main.go" {
		t.Fatalf("got %+v", found)
	}
}

func TestGoModulesFindsNestedModules(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"backend/api", "tools/gen", "scripts"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, mod := range []string{"backend/go.mod", "tools/gen/go.mod"} {
		if err := os.WriteFile(filepath.Join(root, mod), []byte("module x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := goModules(root, []string{"backend/main.go", "backend/api/a.go", "tools/gen/g.go", "scripts/one.go"})
	if want := []string{"backend", "tools/gen"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if ok, _ := (&GolangCI{}).Ready(root, []string{"scripts/one.go"}); ok {
		t.Error("ready with no module to lint")
	}
}

func TestLintersNeverSeeTokens(t *testing.T) {
	got := withoutTokens([]string{"PATH=/bin", "GITHUB_TOKEN=a", "GH_TOKEN=b", "SLOPCOP_GITHUB_TOKEN=c", "HOME=/root"})
	if want := []string{"PATH=/bin", "HOME=/root"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestGolangCIRefusesToCallUncompilableCodeClean(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in linter is a shell script")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "golangci-lint")
	script := `#!/bin/sh
echo '{"Issues":[{"FromLinter":"typecheck","Text":"could not import example.com/gen (replacement directory ./gen does not exist)","Pos":{"Filename":"main.go","Line":3}}]}'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	found, err := (&GolangCI{}).Execute(context.Background(), Run{
		Root: dir, Bin: bin, Paths: []string{"main.go"}, Cfg: config.Default(),
	})
	if err == nil || len(found) != 0 || !strings.Contains(err.Error(), "does not compile") {
		t.Fatalf("got %v, %v", found, err)
	}
}
