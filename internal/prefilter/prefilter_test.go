package prefilter

import (
	"math/rand"
	"strings"
	"testing"
)

func build(literals ...string) *Matcher {
	b := NewBuilder()
	for i, lit := range literals {
		b.Add(lit, i)
	}
	return b.Build()
}

func matched(m *Matcher, text string) map[int32]bool {
	set := m.NewSet()
	set.Reset()
	m.Match(ToLowerASCII(nil, []byte(text)), set)
	out := map[int32]bool{}
	for _, id := range set.IDs {
		out[id] = true
	}
	return out
}

func TestFindsEveryLiteralPresent(t *testing.T) {
	m := build("console.log", "log", "todo", "let's dive in")
	got := matched(m, "  console.log('TODO')")

	// "log" is a suffix of "console.log", so both must be reported: a rule that
	// asked for the shorter one must not be hidden by the longer.
	for _, want := range []int32{0, 1, 2} {
		if !got[want] {
			t.Errorf("literal %d was not found", want)
		}
	}
	if got[3] {
		t.Error("a literal that is not present was reported")
	}
}

func TestMatchingIsCaseInsensitiveThroughFolding(t *testing.T) {
	m := build("hope this helps")
	if !matched(m, "// Hope This Helps!")[0] {
		t.Error("folding did not make the match case-insensitive")
	}
}

func TestOverlappingLiterals(t *testing.T) {
	m := build("abcd", "bc", "cde")
	got := matched(m, "xxabcdexx")
	for _, want := range []int32{0, 1, 2} {
		if !got[want] {
			t.Errorf("overlapping literal %d was missed", want)
		}
	}
}

func TestResetIsCheapAndComplete(t *testing.T) {
	m := build("alpha", "beta")
	set := m.NewSet()

	set.Reset()
	m.Match([]byte("alpha"), set)
	if len(set.IDs) != 1 {
		t.Fatalf("got %d ids, want 1", len(set.IDs))
	}
	set.Reset()
	m.Match([]byte("beta"), set)
	if len(set.IDs) != 1 || set.IDs[0] != 1 {
		t.Fatalf("reset leaked the previous match: %v", set.IDs)
	}
}

func TestNoFalseNegativesAgainstBruteForce(t *testing.T) {
	literals := []string{
		"todo", "fixme", "console.log", "hope this helps", "in a real implementation",
		"getinstance", "not only", "—", "any", "delve", "==", "leverag",
	}
	m := build(literals...)

	rng := rand.New(rand.NewSource(1))
	alphabet := "abcdefgh loginstance=—TODO.:"

	for i := 0; i < 2000; i++ {
		var b strings.Builder
		for j := 0; j < rng.Intn(80); j++ {
			b.WriteByte(alphabet[rng.Intn(len(alphabet))])
		}
		text := b.String()
		lower := strings.ToLower(text)
		got := matched(m, text)

		for id, lit := range literals {
			want := strings.Contains(lower, lit)
			if want && !got[int32(id)] {
				t.Fatalf("missed %q in %q", lit, text)
			}
			if !want && got[int32(id)] {
				t.Fatalf("reported %q in %q, which does not contain it", lit, text)
			}
		}
	}
}

func TestToLowerASCIILeavesMultiByteRunesAlone(t *testing.T) {
	src := []byte("Ünïcode — TEXT")
	got := ToLowerASCII(nil, src)
	if len(got) != len(src) {
		t.Fatalf("folding changed the byte length: %d to %d", len(src), len(got))
	}
	if !strings.Contains(string(got), "—") {
		t.Error("the em dash did not survive folding")
	}
	if !strings.Contains(string(got), "text") {
		t.Error("ASCII was not folded")
	}
}

func BenchmarkMatch(b *testing.B) {
	m := build("todo", "fixme", "console.log", "hope this helps", "leverag", "delve", "getinstance")
	line := ToLowerASCII(nil, []byte("    const result = await client.fetchSomething(options, timeout);"))
	set := m.NewSet()

	b.SetBytes(int64(len(line)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		set.Reset()
		m.Match(line, set)
	}
}
