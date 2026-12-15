package diff

import "testing"

const samplePatch = `diff --git a/src/app.js b/src/app.js
index 1111111..2222222 100644
--- a/src/app.js
+++ b/src/app.js
@@ -1,4 +1,6 @@
 const a = 1;
-const b = 2;
+const b = 3;
+const c = 4;
 const d = 5;
+const e = 6;
 const f = 7;
diff --git a/gone.txt b/gone.txt
deleted file mode 100644
--- a/gone.txt
+++ /dev/null
@@ -1 +0,0 @@
-bye
diff --git a/logo.png b/logo.png
index 3333333..4444444 100644
Binary files a/logo.png and b/logo.png differ
`

func TestParse(t *testing.T) {
	files := Parse([]byte(samplePatch))
	if len(files) != 1 {
		t.Fatalf("got %d files, want 1: a deletion has no new content and a binary has no patch", len(files))
	}
	if files[0].Path != "src/app.js" {
		t.Errorf("path is %q, want src/app.js", files[0].Path)
	}
	if files[0].Added != 3 || files[0].Removed != 1 {
		t.Errorf("counted %d added and %d removed, want 3 and 1", files[0].Added, files[0].Removed)
	}
}

// Line numbers have to be the ones in the new file, or every annotation lands
// somewhere other than the line it is about.
func TestAddedLinesCarryNewFileNumbers(t *testing.T) {
	files := Parse([]byte(samplePatch))
	added := AddedLines(files[0].Patch)

	want := []struct {
		num  int
		text string
	}{
		{2, "const b = 3;"},
		{3, "const c = 4;"},
		{5, "const e = 6;"},
	}
	if len(added) != len(want) {
		t.Fatalf("got %d added lines, want %d: %v", len(added), len(want), added)
	}
	for i, w := range want {
		if added[i].Num != w.num || string(added[i].Text) != w.text {
			t.Errorf("line %d: got %d %q, want %d %q", i, added[i].Num, added[i].Text, w.num, w.text)
		}
	}
}

func TestNoNewlineMarkerIsNotALine(t *testing.T) {
	patch := []byte("@@ -1 +1,2 @@\n-old\n+new\n\\ No newline at end of file\n+another")
	added := AddedLines(patch)
	if len(added) != 2 {
		t.Fatalf("got %d added lines, want 2: %v", len(added), added)
	}
	if added[1].Num != 2 {
		t.Errorf("the backslash marker advanced the line counter: got %d, want 2", added[1].Num)
	}
}

func TestRenameKeepsThePreviousPath(t *testing.T) {
	patch := []byte(`diff --git a/old.go b/new.go
similarity index 90%
rename from old.go
rename to new.go
--- a/old.go
+++ b/new.go
@@ -1,2 +1,2 @@
 package p
+// added
`)
	files := Parse(patch)
	if len(files) != 1 {
		t.Fatalf("got %d files, want 1", len(files))
	}
	if files[0].Previous != "old.go" || files[0].Path != "new.go" {
		t.Errorf("got %q -> %q, want old.go -> new.go", files[0].Previous, files[0].Path)
	}
}

func TestEmptyInput(t *testing.T) {
	if got := Parse(nil); len(got) != 0 {
		t.Errorf("parsing nothing produced %d files", len(got))
	}
	if got := AddedLines(nil); len(got) != 0 {
		t.Errorf("an empty patch produced %d lines", len(got))
	}
}
