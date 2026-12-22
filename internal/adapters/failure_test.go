package adapters

import (
	"os"
	"path/filepath"
	"testing"
)

// A linter prints the path a file is really at. A root reached through a
// symlink must still lead back to the same repository-relative path, or every
// finding is filed under a file that is not in the scan.
func TestRelativeSeesThroughASymlinkedRoot(t *testing.T) {
	physical, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "checkout")
	if err := os.Symlink(physical, link); err != nil {
		t.Skip("cannot make a symlink here")
	}
	if got := relative(link, filepath.Join(physical, "pkg", "a.go")); got != "pkg/a.go" {
		t.Errorf("got %s, want pkg/a.go", got)
	}
}
