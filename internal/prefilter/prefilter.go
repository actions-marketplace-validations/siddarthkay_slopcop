// Package prefilter answers one question fast: which of the several hundred
// regex rules have any chance of matching this line?
//
// Running every regex against every line of a large repository is the whole
// cost of a scan. Nearly every rule requires some literal substring to be
// present, so one pass of an Aho-Corasick automaton over the lowercased line
// narrows a few hundred candidate rules down to zero or one, and only those
// are run for real. On typical source this rejects well over 99% of rule and
// line pairs with a single table lookup per byte.
package prefilter

// Matcher is a compiled, deterministic Aho-Corasick automaton. Failure links
// are folded into the transition table at build time, so matching is exactly
// one array read per input byte.
type Matcher struct {
	next  []int32   // flat n*256 transition table
	out   [][]int32 // rule ids whose literal ends at this state
	nodes int
	ids   int
}

// Builder accumulates literals before the table is built.
type Builder struct {
	trie  []node
	maxID int32
}

type node struct {
	next [256]int32
	out  []int32
	fail int32
}

// NewBuilder returns an empty builder with a root state.
func NewBuilder() *Builder {
	return &Builder{trie: []node{{}}}
}

// Add registers a literal that, when present, makes rule id a candidate. The
// literal must already be lowercase; Match lowercases its input to suit.
func (b *Builder) Add(literal string, id int) {
	if literal == "" {
		return
	}
	if int32(id) > b.maxID {
		b.maxID = int32(id)
	}
	cur := int32(0)
	for i := 0; i < len(literal); i++ {
		c := literal[i]
		if nxt := b.trie[cur].next[c]; nxt != 0 {
			cur = nxt
			continue
		}
		b.trie = append(b.trie, node{})
		nxt := int32(len(b.trie) - 1)
		b.trie[cur].next[c] = nxt
		cur = nxt
	}
	b.trie[cur].out = appendUnique(b.trie[cur].out, int32(id))
}

// Build computes failure links, folds them into the transition table and
// returns the finished matcher.
func (b *Builder) Build() *Matcher {
	// Breadth-first: a state's failure link is only correct once its parent's
	// is, and the parent is always at a shallower depth.
	queue := make([]int32, 0, len(b.trie))
	for c := 0; c < 256; c++ {
		s := b.trie[0].next[c]
		if s == 0 {
			continue
		}
		b.trie[s].fail = 0
		queue = append(queue, s)
	}

	for i := 0; i < len(queue); i++ {
		cur := queue[i]
		// Outputs of the failure state are also outputs here: "console.log"
		// ending implies "log" ended too, if some rule asked for "log".
		b.trie[cur].out = mergeOut(b.trie[cur].out, b.trie[b.trie[cur].fail].out)

		for c := 0; c < 256; c++ {
			nxt := b.trie[cur].next[c]
			if nxt == 0 {
				// Absent edge becomes the failure state's edge. After this
				// pass the table is a DFA with no failure walking at match time.
				b.trie[cur].next[c] = b.trie[b.trie[cur].fail].next[c]
				continue
			}
			b.trie[nxt].fail = b.trie[b.trie[cur].fail].next[c]
			queue = append(queue, nxt)
		}
	}

	m := &Matcher{
		next:  make([]int32, len(b.trie)*256),
		out:   make([][]int32, len(b.trie)),
		nodes: len(b.trie),
		ids:   int(b.maxID) + 1,
	}
	for i := range b.trie {
		copy(m.next[i*256:(i+1)*256], b.trie[i].next[:])
		m.out[i] = b.trie[i].out
	}
	return m
}

// Nodes reports the automaton size, for the doctor command.
func (m *Matcher) Nodes() int { return m.nodes }

// Set collects candidate rule ids without allocating per call. The generation
// counter means a reset is an increment rather than a clear of the whole array.
type Set struct {
	seen []uint32
	gen  uint32
	IDs  []int32
}

// NewSet returns a set sized for the matcher's rule ids.
func (m *Matcher) NewSet() *Set {
	return &Set{seen: make([]uint32, m.ids), IDs: make([]int32, 0, 16)}
}

// Reset empties the set.
func (s *Set) Reset() {
	s.gen++
	s.IDs = s.IDs[:0]
}

func (s *Set) add(id int32) {
	if s.seen[id] == s.gen {
		return
	}
	s.seen[id] = s.gen
	s.IDs = append(s.IDs, id)
}

// Match appends to set the ids of every literal found in lower, which the
// caller must have already folded to lowercase.
func (m *Matcher) Match(lower []byte, set *Set) {
	state := int32(0)
	for i := 0; i < len(lower); i++ {
		state = m.next[int(state)<<8|int(lower[i])]
		if state == 0 {
			continue
		}
		for _, id := range m.out[state] {
			set.add(id)
		}
	}
}

// ToLowerASCII folds src into dst, growing dst as needed. Only ASCII letters
// are folded: rule literals are ASCII, and leaving multi-byte runes alone keeps
// byte offsets stable and the loop branch-free.
func ToLowerASCII(dst, src []byte) []byte {
	if cap(dst) < len(src) {
		dst = make([]byte, len(src))
	}
	dst = dst[:len(src)]
	for i := 0; i < len(src); i++ {
		c := src[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		dst[i] = c
	}
	return dst
}

func appendUnique(list []int32, id int32) []int32 {
	for _, x := range list {
		if x == id {
			return list
		}
	}
	return append(list, id)
}

func mergeOut(dst, src []int32) []int32 {
	for _, id := range src {
		dst = appendUnique(dst, id)
	}
	return dst
}
