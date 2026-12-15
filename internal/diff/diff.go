// Package diff parses unified diffs. SlopCop judges added lines only: a pull
// request is answerable for what it adds, and annotating code the author never
// touched is how a check gets ignored.
package diff

import (
	"bytes"
	"strconv"

	"github.com/siddarthkay/slopcop/internal/source"
)

// File is one file's patch, in the shape GitHub's API also returns.
type File struct {
	Path string
	// Previous is set on a rename, so a moved file is not reported as newly
	// written slop.
	Previous string
	Patch    []byte
	Added    int
	Removed  int
	Binary   bool
}

// AddedLines returns the added lines of a patch with their line numbers in the
// new file.
func AddedLines(patch []byte) []source.Entry {
	if len(patch) == 0 {
		return nil
	}
	var (
		out    []source.Entry
		lineNo int
	)
	for _, line := range splitLines(patch) {
		if n, ok := hunkStart(line); ok {
			lineNo = n
			continue
		}
		if lineNo == 0 {
			continue
		}
		switch {
		case len(line) > 0 && line[0] == '+':
			out = append(out, source.Entry{Num: lineNo, Text: line[1:]})
			lineNo++
		case len(line) > 0 && (line[0] == '-' || line[0] == '\\'):
			// A removal does not advance the new file, and "\ No newline at end
			// of file" is not a line at all.
		default:
			lineNo++
		}
	}
	return out
}

// hunkStart reads the new-file start line out of an @@ header.
func hunkStart(line []byte) (int, bool) {
	if !bytes.HasPrefix(line, []byte("@@ ")) {
		return 0, false
	}
	i := bytes.IndexByte(line, '+')
	if i < 0 {
		return 0, false
	}
	rest := line[i+1:]
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	n, err := strconv.Atoi(string(rest[:end]))
	if err != nil {
		return 0, false
	}
	return n, true
}

// Parse splits a multi-file `git diff` into files.
func Parse(diff []byte) []File {
	var (
		files   []File
		current *File
	)
	flush := func() {
		if current != nil && current.Path != "" {
			files = append(files, *current)
		}
	}

	for _, line := range splitLines(diff) {
		switch {
		case bytes.HasPrefix(line, []byte("diff --git ")):
			flush()
			current = &File{}
		case current == nil:
			// Preamble before the first file header.
		case bytes.HasPrefix(line, []byte("rename from ")):
			current.Previous = string(bytes.TrimSpace(line[len("rename from "):]))
		case bytes.HasPrefix(line, []byte("Binary files ")):
			current.Binary = true
		case bytes.HasPrefix(line, []byte("+++ ")):
			path := string(bytes.TrimSpace(line[4:]))
			if path == "/dev/null" {
				current.Path = ""
				continue
			}
			current.Path = stripPrefix(path)
		case bytes.HasPrefix(line, []byte("--- ")),
			bytes.HasPrefix(line, []byte("index ")),
			bytes.HasPrefix(line, []byte("new file mode")),
			bytes.HasPrefix(line, []byte("deleted file mode")),
			bytes.HasPrefix(line, []byte("old mode")),
			bytes.HasPrefix(line, []byte("new mode")),
			bytes.HasPrefix(line, []byte("similarity index")),
			bytes.HasPrefix(line, []byte("rename to ")):
			// Header noise that is not part of the patch body.
		default:
			if current.Path == "" {
				continue
			}
			if len(current.Patch) > 0 {
				current.Patch = append(current.Patch, '\n')
			}
			current.Patch = append(current.Patch, line...)
			if len(line) > 0 && line[0] == '+' {
				current.Added++
			}
			if len(line) > 0 && line[0] == '-' {
				current.Removed++
			}
		}
	}
	flush()
	return files
}

// stripPrefix removes git's a/ and b/ path prefixes.
func stripPrefix(path string) string {
	if len(path) > 2 && (path[:2] == "b/" || path[:2] == "a/") {
		return path[2:]
	}
	return path
}

func splitLines(b []byte) [][]byte {
	if len(b) == 0 {
		return nil
	}
	lines := bytes.Split(b, []byte{'\n'})
	for i, l := range lines {
		if n := len(l); n > 0 && l[n-1] == '\r' {
			lines[i] = l[:n-1]
		}
	}
	return lines
}
