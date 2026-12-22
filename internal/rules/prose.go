package rules

import (
	"bytes"
	"unicode/utf8"

	"github.com/siddarthkay/slopcop/internal/finding"
)

// Prose rules run on human language wherever it appears: source comments,
// markdown, pull request bodies, commit messages. They are the writing tells
// that survive when a model's output is pasted in without being read.
//
// Severity discipline: a pattern is an error only when a human writing plainly
// would essentially never produce it. Everything a careful writer might still
// type is a warning, and stylistic preferences are info. A rule that fires on
// honest prose gets the whole check ignored, which costs more than the rule
// ever saved.
var proseRules = []*Rule{
	{
		ID: "prose/binary-contrast",
		// One contrast is how an engineer corrects a wrong assumption. It is
		// the third in a page that reads as a tell, and density/prose-tells is
		// the rule that counts.
		Severity: finding.Info,
		Target:   Prose,
		Message:  `Binary contrast ("It's not X, it's Y"). State the thing directly.`,
		Lits:     []string{"not"},
		Pattern:  `(?i)\b(?:it|this|that)(?:'s| is| was)\s+not\s+(?:just\s+)?[\w\s]{1,25}[,.—-]+\s*(?:it|this|that)?(?:'s| is)\b`,
		Hits: []string{
			"It's not a cache, it's an index.",
			"This is not just a refactor — it is a rewrite.",
		},
		Misses: []string{
			"This is not supported on Windows.",
			"It was not clear which branch was current.",
		},
	},
	{
		ID:       "prose/throat-clearing",
		Severity: finding.Error,
		Target:   Prose,
		Message:  "Throat-clearing opener. Delete it and start at the point.",
		Lits: []string{
			"s the thing", "s dive in", "dive deeper", "break this down", "break it down",
			"unpack this", "unpack it", "in today", "in the world of", "in the realm of",
			"at the end of the day", "when it comes to", "without further ado",
			"look no further", "buckle up", "s get started", "s explore", "s take a look",
			"first things first", "spoiler alert", "the bottom line", "rest assured",
		},
		Pattern: `(?i)\b(?:here'?s the thing|let'?s dive in|div(?:e|ing) deeper|let'?s (?:break|unpack) (?:this|it) (?:down)?|in today'?s [\w-]+ world|in the (?:world|realm) of|at the end of the day|when it comes to|without further ado|look no further|buckle up|let'?s get started|let'?s explore|let'?s take a look|first things first|spoiler alert|the bottom line is|rest assured)\b`,
		Hits: []string{
			"Here's the thing: the cache is cold on boot.",
			"Let's dive in and see how the parser works.",
			"In today's fast-paced world, latency matters.",
			"When it comes to retries, back off exponentially.",
		},
		Misses: []string{
			"The thing returned by New is not safe for concurrent use.",
			"Dive is the name of the tool that inspects image layers.",
		},
	},
	{
		ID:       "prose/faux-insight",
		Severity: finding.Error,
		Target:   Prose,
		Message:  "Faux-insight setup. Say the fact, skip the reveal.",
		Lits: []string{
			"nobody tells you", "no one tells you", "most people", "s what most",
			"s what nobody", "the secret is", "the secret here", "the trick is",
			"the catch is", "the kicker", "but here's the", "but heres the",
			"what you need to know", "game changer",
		},
		Pattern: `(?i)\b(?:what (?:nobody|no one|most people) (?:tells you|realis\w+|realiz\w+|knows?)|here'?s what (?:most|nobody|no one)|the (?:secret|trick|catch|kicker) (?:is|here)|but here'?s the|here'?s what you need to know|(?:a|the) game.?changer)\b`,
		Hits: []string{
			"What nobody tells you is that the lock is reentrant.",
			"The trick is to preallocate the slice.",
			"But here's the part that bites: the writer never flushes.",
		},
		Misses: []string{
			"The secret key is read from the environment.",
			"Most people on the team use the make target.",
		},
	},
	{
		ID:       "prose/negative-listing",
		Severity: finding.Warn,
		Target:   Prose,
		Message:  `Negative listing ("Not X. Not Y. A Z."). Describe what it is.`,
		Lits:     []string{"not"},
		Pattern:  `\bNot (?:a |an |just )?[\w\s]{1,25}\.\s+Not (?:a |an |just )?[\w\s]{1,25}\.`,
		Hits:     []string{"Not a framework. Not a library. A convention."},
		Misses:   []string{"Not supported. See the compatibility table."},
	},
	{
		ID: "prose/importance-inflation",
		// "robust" and "comprehensive" have literal technical uses, and no
		// word list identifies a text from one hit. The rate is judged by
		// density/prose-tells.
		Severity: finding.Info,
		Target:   Prose,
		Message:  "Importance inflation. Cut the adjective or replace it with a measurement.",
		Lits: []string{
			"pivotal", "game-chang", "game chang", "gamechang", "revolutionis", "revolutioniz",
			"cutting-edge", "cutting edge", "state-of-the-art", "state of the art",
			"best-in-class", "best in class", "unparalleled", "paradigm shift", "seamless",
			"robust", "comprehensive", "blazing", "world-class", "top-notch", "top notch",
			"next-generation", "next generation", "battle-tested", "battle tested",
			"industry-leading", "supercharg", "turbocharg", "bulletproof",
		},
		Pattern: `(?i)\b(?:pivotal|game[- ]?chang\w+|revolutionis\w+|revolutioniz\w+|cutting[- ]edge|state[- ]of[- ]the[- ]art|best[- ]in[- ]class|unparalleled|paradigm shift\w*|seamless\w*|robust\w*|comprehensive\w*|blazing\w*|world[- ]class|top[- ]notch|next[- ]gener\w+|battle[- ]tested|industry[- ]leading|supercharg\w+|turbocharg\w+|bulletproof)\b`,
		Hits: []string{
			"A robust, comprehensive solution for state management.",
			"Blazing fast lookups with a cutting-edge index.",
		},
		Misses: []string{
			"Retries make the upload tolerant of a dropped connection.",
			"The index halves p99 lookup time.",
		},
	},
	{
		ID:       "prose/weasel-attribution",
		Severity: finding.Error,
		Target:   Prose,
		Message:  "Weasel attribution. Cite the source or drop the claim.",
		Lits: []string{
			"experts agree", "experts say", "expert agree", "studies show", "research shows",
			"research suggests", "widely known", "generally known", "widely accepted",
			"generally accepted", "widely agreed", "many believe", "some would say",
			"some would argue", "it is often said", "it's often said", "commonly considered",
		},
		Pattern: `(?i)\b(?:experts? (?:agree|say)|studies show|research (?:shows|suggests)|it is (?:widely|generally) (?:known|accepted|agreed)|many believe|some would (?:say|argue)|it'?s (?:often|widely) said|commonly considered)\b`,
		Hits: []string{
			"Studies show that smaller pull requests get better reviews.",
			"It is widely accepted that mutexes are cheaper here.",
		},
		Misses: []string{"The benchmark in bench_test.go shows a 3x improvement."},
	},
	{
		ID: "prose/fake-strong-verbs",
		// As with importance-inflation: weak evidence per hit, judged as a
		// rate by density/prose-tells.
		Severity: finding.Info,
		Target:   Prose,
		Message:  "Inflated verb. Use the plain one.",
		Lits: []string{
			"serves as", "acts as a", "plays a key role", "plays a vital role",
			"plays a crucial role", "plays a critical role", "plays a significant role",
			"centralised hub", "centralized hub", "underscores", "underscoring",
			"highlights the importance", "highlighting the importance", "delve", "delving",
			"navigate the complex", "navigating the complex", "navigate the landscape",
			"unlock the", "unlocks the", "harness the power", "harnessing the power",
			"leverag", "elevate your", "streamlin", "empower", "foster a", "unleash",
			"testament to", "tapestry", "meticulous", "boasts a", "a myriad of",
			"a plethora of",
		},
		Pattern: `(?i)\b(?:serves as|acts as a|plays a (?:key|vital|crucial|critical|significant) role|centrali[sz]ed hub|underscor(?:es|ing)|highlight\w* the importance|delv\w+|navigat\w+ the (?:complexit|landscape)|unlock\w* the|harness\w* the power|leverag\w+|elevat\w+ your|streamlin\w+|empower\w+|foster\w+ a|unleash\w*|testament to|tapestry|meticulous\w*|boasts an?|a (?:myriad|plethora) of)\b`,
		Hits: []string{
			"This module serves as the entry point for the daemon.",
			"We leverage the existing connection pool.",
			"Let's delve into the retry semantics.",
		},
		Misses: []string{
			"This module is the entry point for the daemon.",
			"Reuse the existing connection pool.",
		},
	},
	{
		ID: "prose/connector-slop",
		// A transition word on its own is a documented non-indicator. It
		// counts toward density/prose-tells and is otherwise a style note.
		Severity: finding.Info,
		Target:   Prose,
		Message:  "Essay connector. Start the sentence with its content.",
		Lits: []string{
			"moreover", "furthermore", "additionally", "notably", "importantly",
			"in conclusion", "in summary", "to summarise", "to summarize", "overall",
			"ultimately", "that said",
		},
		Pattern: `(?i)^\s*(?:moreover|furthermore|additionally|notably|importantly|in conclusion|in summary|to summari[sz]e|overall|ultimately|that said)\b[,:]`,
		Hits: []string{
			"Moreover, the writer flushes on close.",
			"Additionally: the timeout is configurable.",
		},
		Misses: []string{"Overall latency dropped by 12ms."},
	},
	{
		ID:       "prose/not-only-but-also",
		Severity: finding.Warn,
		Target:   Prose,
		Message:  `"Not only X but also Y". Use two sentences or one list.`,
		Lits:     []string{"not only"},
		Pattern:  `(?i)\bnot only\b[^\n]{1,60}\bbut also\b`,
		Hits:     []string{"Not only does it retry, but also backs off."},
		Misses:   []string{"Not only the leader writes to the log."},
	},
	{
		ID:       "prose/rule-of-three-inflation",
		Severity: finding.Warn,
		Target:   Prose,
		Message:  "Adjective triad. Keep the one that is true.",
		Lits: []string{
			"fast", "simple", "clean", "safe", "easy", "scalable", "maintainable",
			"reliable", "flexible", "efficient", "secure", "modular",
		},
		Pattern: `(?i)\b(?:fast|simple|clean|safe|easy|scalable|maintainable|reliable|flexible|efficient|secure|modular),\s+(?:fast|simple|clean|safe|easy|scalable|maintainable|reliable|flexible|efficient|secure|modular),?\s+and\s+(?:fast|simple|clean|safe|easy|scalable|maintainable|reliable|flexible|efficient|secure|modular)\b`,
		Hits:    []string{"Fast, simple and reliable message delivery."},
		Misses:  []string{"The delivery path is simple and reliable."},
	},
	{
		ID:       "prose/hedging",
		Severity: finding.Warn,
		Target:   Prose,
		Message:  "Hedging. Commit to a claim or delete the sentence.",
		Lits: []string{
			"might potentially", "may or may not", "could possibly", "it seems that",
			"it appears that", "arguably", "in some sense", "more or less",
			"generally speaking", "for the most part", "to some extent",
		},
		Pattern: `(?i)\b(?:might potentially|may or may not|could possibly|it seems that|it appears that|arguably|in some sense|more or less|generally speaking|for the most part|to some extent)\b`,
		Hits:    []string{"It seems that the connection is reused."},
		Misses:  []string{"The connection is reused unless the server closes it."},
	},
	{
		ID:       "prose/filler-preamble",
		Severity: finding.Error,
		Target:   Prose,
		Message:  "Filler preamble. The sentence after it is the sentence.",
		Lits: []string{
			"worth noting", "important to note", "worth mentioning", "please note that",
			"keep in mind that", "as you can see", "as mentioned above",
			"as mentioned earlier", "as we discussed", "needless to say",
			"in order to better", "it should be noted",
		},
		Pattern: `(?i)\b(?:it'?s (?:worth|important) (?:noting|to note|mentioning)|please note that|keep in mind that|as (?:you can see|mentioned (?:above|earlier)|we discussed)|needless to say|in order to better|it should be noted)\b`,
		Hits:    []string{"It's worth noting that the buffer is reused."},
		Misses:  []string{"The buffer is reused across calls."},
	},
	{
		ID:       "prose/self-praise",
		Severity: finding.Error,
		Target:   Prose,
		Message:  "Self-praise. Let the code argue for itself.",
		Lits: []string{
			"elegant solution", "clean solution", "neat solution", "clever solution",
			"elegant approach", "clean approach", "neat approach", "clever approach",
			"elegant implementation", "clean implementation", "neat implementation",
			"nicely handles", "gracefully handles", "beautifully", "handles this elegantly",
		},
		Pattern: `(?i)\b(?:this (?:elegant|clean|neat|clever) (?:solution|approach|implementation)|(?:nicely|gracefully|elegantly) handles|handles (?:this|it) (?:elegantly|gracefully)|beautifully)\b`,
		Hits:    []string{"This elegant solution avoids the extra allocation."},
		Misses:  []string{"Avoids the extra allocation."},
	},
	{
		ID:       "prose/wordy-connector",
		Severity: finding.Info,
		Target:   Prose,
		Message:  "Padding. Say it in fewer words.",
		Lits: []string{
			"due to the fact that", "at this point in time", "in the event that",
			"for the purpose of", "with regard to", "in spite of the fact",
			"a large number of", "the vast majority of", "utilise", "utilize",
		},
		Pattern: `(?i)\b(?:due to the fact that|at this point in time|in the event that|for the purpose of|with regard to|in spite of the fact|a large number of|the vast majority of|utili[sz]e[sd]?)\b`,
		Hits:    []string{"Due to the fact that the socket is non-blocking, ..."},
		Misses:  []string{"Because the socket is non-blocking, ..."},
	},
	{
		ID: "prose/em-dash-pileup",
		// Models were tuned away from the em dash during 2026, so what this
		// still finds is more often a person's habit than a machine's.
		Severity: finding.Info,
		Target:   Prose,
		Message:  "Three or more em dashes in one line. Use commas or full stops.",
		Lits:     []string{"—"},
		Fn:       func(c *Ctx) bool { return CountEmDashes(c.Text) >= 3 },
		Hits:     []string{"The parser — which is generated — reads the whole file — twice."},
		Misses:   []string{"The parser — which is generated — reads the whole file."},
	},
	{
		ID:       "prose/emoji",
		Severity: finding.Warn,
		Target:   Prose,
		Message:  "Emoji in prose. Remove it.",
		Fn: func(c *Ctx) bool {
			// A heading has its own rule; reporting both would be one problem
			// counted twice.
			t := trimmed(c.Text)
			return HasEmoji(t) && (len(t) == 0 || t[0] != '#')
		},
		Hits:   []string{"Ship it 🚀"},
		Misses: []string{"Ship it."},
	},
	{
		ID:       "prose/heading-emoji",
		Severity: finding.Warn,
		Target:   Prose,
		Message:  "Emoji in a heading. Headings are an index, not decoration.",
		Lits:     []string{"#"},
		Fn: func(c *Ctx) bool {
			t := trimmed(c.Text)
			return len(t) > 0 && t[0] == '#' && HasEmoji(t)
		},
		Hits:   []string{"## 🎯 Goals"},
		Misses: []string{"## Goals"},
	},
}

// CountEmDashes counts em dashes, ignoring one that fills a markdown table cell
// on its own, where it means "not applicable" rather than a dash in a sentence.
func CountEmDashes(text []byte) int {
	dash := []byte("—")
	total := bytes.Count(text, dash)
	if total == 0 {
		return 0
	}
	cells := 0
	for i := 0; i+len(dash) <= len(text); i++ {
		if !bytes.HasPrefix(text[i:], dash) {
			continue
		}
		before := bytes.TrimRight(text[:i], " \t")
		after := bytes.TrimLeft(text[i+len(dash):], " \t")
		leftPipe := len(before) > 0 && before[len(before)-1] == '|'
		rightPipe := len(after) == 0 || after[0] == '|'
		if leftPipe && rightPipe {
			cells++
		}
	}
	return total - cells
}

// emojiRanges are the blocks that carry pictographs. A code point outside them
// is a symbol somebody meant, like × or ±, and is left alone.
var emojiRanges = [...][2]rune{
	{0x1F000, 0x1FAFF}, // mahjong through symbols-and-pictographs-extended-A
	{0x2600, 0x27BF},   // misc symbols and dingbats
	{0x2B00, 0x2BFF},   // misc symbols and arrows
	{0xFE0F, 0xFE0F},   // variation selector-16, the emoji presentation marker
	{0x1F1E6, 0x1F1FF}, // regional indicators
	{0x2049, 0x2049},   // interrobang
	{0x203C, 0x203C},   // double exclamation
}

// HasEmoji reports whether the text carries a pictograph. The ASCII fast path
// matters: nearly every line is ASCII, and decoding runes on all of them would
// cost more than every regex in the registry.
func HasEmoji(text []byte) bool {
	high := false
	for _, b := range text {
		if b >= 0xC2 {
			high = true
			break
		}
	}
	if !high {
		return false
	}
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRune(text[i:])
		i += size
		if r < 0x2000 {
			continue
		}
		for _, rng := range emojiRanges {
			if r >= rng[0] && r <= rng[1] {
				return true
			}
		}
	}
	return false
}
