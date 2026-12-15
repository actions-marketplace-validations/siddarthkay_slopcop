package source

import "testing"

func TestClassify(t *testing.T) {
	cases := []struct {
		name    string
		path    string
		content string
		want    []Line
	}{
		{
			name:    "a slash inside a string is not a comment",
			path:    "a.go",
			content: `url := "https://example.com" // the real comment`,
			want: []Line{{
				Kind:    KindTrailing,
				Code:    []byte(`url := "https://example.com" `),
				Comment: []byte("the real comment"),
			}},
		},
		{
			name:    "block comment spans lines",
			path:    "a.go",
			content: "/* first\n * second\n */\ncode()",
			want: []Line{
				{Kind: KindComment, Comment: []byte("first")},
				{Kind: KindComment, Comment: []byte("second")},
				{Kind: KindComment, Comment: []byte("")},
				{Kind: KindCode, Code: []byte("code()")},
			},
		},
		{
			name:    "a preprocessor directive is not a comment",
			path:    "a.c",
			content: "#include <stdio.h>",
			want:    []Line{{Kind: KindCode, Code: []byte("#include <stdio.h>")}},
		},
		{
			name:    "a shebang is not a comment",
			path:    "run.sh",
			content: "#!/bin/sh\n# but this is",
			want: []Line{
				{Kind: KindCode, Code: []byte("#!/bin/sh")},
				{Kind: KindComment, Comment: []byte("but this is")},
			},
		},
		{
			name:    "a python docstring reads as a comment",
			path:    "a.py",
			content: `"""` + "\nthe docstring\n" + `"""` + "\nx = 1",
			want: []Line{
				{Kind: KindComment, Comment: []byte("")},
				{Kind: KindComment, Comment: []byte("the docstring")},
				{Kind: KindComment, Comment: []byte("")},
				{Kind: KindCode, Code: []byte("x = 1")},
			},
		},
		{
			name:    "a fenced block in markdown is a sample, not prose",
			path:    "a.md",
			content: "prose here\n```\nnot prose\n```\nprose again",
			want: []Line{
				{Kind: KindProse, Comment: []byte("prose here")},
				{Kind: KindFenced},
				{Kind: KindFenced, Code: []byte("not prose")},
				{Kind: KindFenced},
				{Kind: KindProse, Comment: []byte("prose again")},
			},
		},
		{
			name:    "repeated markers are stripped",
			path:    "a.rs",
			content: "/// doc comment",
			want:    []Line{{Kind: KindComment, Comment: []byte("doc comment")}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Parse(tc.path, []byte(tc.content))
			if len(got.Lines) != len(tc.want) {
				t.Fatalf("got %d lines, want %d", len(got.Lines), len(tc.want))
			}
			for i, want := range tc.want {
				line := got.Lines[i]
				if line.Kind != want.Kind {
					t.Errorf("line %d: kind %d, want %d", i+1, line.Kind, want.Kind)
				}
				if want.Comment != nil && string(line.Comment) != string(want.Comment) {
					t.Errorf("line %d: comment %q, want %q", i+1, line.Comment, want.Comment)
				}
				if want.Code != nil && string(line.Code) != string(want.Code) {
					t.Errorf("line %d: code %q, want %q", i+1, line.Code, want.Code)
				}
			}
		})
	}
}

func TestLineNumbersSurviveCarriageReturns(t *testing.T) {
	f := Parse("a.go", []byte("one\r\ntwo\r\nthree"))
	if len(f.Lines) != 3 {
		t.Fatalf("got %d lines, want 3", len(f.Lines))
	}
	if string(f.Lines[1].Raw) != "two" {
		t.Errorf("line 2 is %q, want %q", f.Lines[1].Raw, "two")
	}
	if f.Lines[2].Num != 3 {
		t.Errorf("third line is numbered %d, want 3", f.Lines[2].Num)
	}
}

func TestIndentUnit(t *testing.T) {
	two := Parse("a.js", []byte("a\n  b\n    c\n"))
	if got := two.IndentUnit(); got != 2 {
		t.Errorf("two-space file reports unit %d, want 2", got)
	}
	four := Parse("a.js", []byte("a\n    b\n        c\n"))
	if got := four.IndentUnit(); got != 4 {
		t.Errorf("four-space file reports unit %d, want 4", got)
	}
}

func TestIdentifierWords(t *testing.T) {
	cases := map[string][]string{
		"getUserName":      {"get", "user", "name"},
		"user_id":          {"user", "id"},
		"HTTPServer":       {"httpserver"},
		"parse2Things":     {"parse2", "things"},
		"x.foo(barBaz, 1)": {"x", "foo", "bar", "baz"},
	}
	for input, want := range cases {
		got := IdentifierWords([]byte(input), nil)
		if len(got) != len(want) {
			t.Errorf("%q: got %v, want %v", input, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%q: got %v, want %v", input, got, want)
				break
			}
		}
	}
}
