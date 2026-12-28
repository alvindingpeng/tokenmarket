package guard

import (
	"slices"
	"strings"
)

// Rule defines a single keyword rule compiled into the Aho-Corasick automaton.
type Rule struct {
	Word     string
	Category string
	Action   string // block | redact | audit
}

// Match records a single rule match span (in rune indices of the lowered input).
type Match struct {
	Word     string `json:"word"`
	Category string `json:"category"`
	Action   string `json:"action"`
	Start    int    `json:"-"`
	End      int    `json:"-"`
}

// Result summarizes the outcome of scanning a text string.
type Result struct {
	Blocked    bool            `json:"blocked"`
	Action     string          `json:"action"`
	Matches    []Match         `json:"matches,omitempty"`
	Categories map[string]bool `json:"categories,omitempty"`
	Redacted   string          `json:"redacted,omitempty"`
}

type node struct {
	next   map[rune]*node
	fail   *node
	output []Rule
}

// Matcher is an immutable, goroutine-safe Unicode rune Aho-Corasick matcher.
type Matcher struct {
	root *node
	size int
}

// NewMatcher compiles rules into a case-insensitive rune Aho-Corasick automaton.
func NewMatcher(rules []Rule) *Matcher {
	root := &node{next: make(map[rune]*node)}
	size := 0
	for _, r := range rules {
		word := strings.ToLower(strings.TrimSpace(r.Word))
		if word == "" {
			continue
		}
		action := r.Action
		if action != "block" && action != "redact" && action != "audit" {
			action = "block"
		}
		cat := strings.TrimSpace(r.Category)
		if cat == "" {
			cat = "custom"
		}
		cur := root
		for _, ch := range word {
			nxt := cur.next[ch]
			if nxt == nil {
				nxt = &node{next: make(map[rune]*node)}
				cur.next[ch] = nxt
			}
			cur = nxt
		}
		cur.output = append(cur.output, Rule{Word: r.Word, Category: cat, Action: action})
		size++
	}
	if size == 0 {
		return &Matcher{root: root, size: 0}
	}

	// Build failure links via BFS.
	queue := make([]*node, 0, len(root.next))
	for _, child := range root.next {
		child.fail = root
		queue = append(queue, child)
	}
	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		for ch, nxt := range cur.next {
			f := cur.fail
			for f != nil && f != root && f.next[ch] == nil {
				f = f.fail
			}
			if target := f.next[ch]; target != nil && target != nxt {
				nxt.fail = target
			} else {
				nxt.fail = root
			}
			if len(nxt.fail.output) > 0 {
				nxt.output = append(nxt.output, nxt.fail.output...)
			}
			queue = append(queue, nxt)
		}
	}
	return &Matcher{root: root, size: size}
}

func actionRank(a string) int {
	switch a {
	case "block":
		return 3
	case "redact":
		return 2
	case "audit":
		return 1
	default:
		return 0
	}
}

// Len returns the number of compiled rules.
func (m *Matcher) Len() int {
	if m == nil {
		return 0
	}
	return m.size
}

// Match scans text for all matching rules and applies redaction when needed.
func (m *Matcher) Match(text string) Result {
	if m == nil || m.size == 0 || text == "" {
		return Result{Redacted: text}
	}
	origRunes := []rune(text)
	lowerRunes := make([]rune, len(origRunes))
	for i, r := range origRunes {
		for _, lr := range strings.ToLower(string(r)) {
			lowerRunes[i] = lr
			break
		}
	}
	// If lowercasing changed rune count (rare Unicode cases like Turkish İ),
	// fall back cleanly to lowercased slice for matching.
	matchRunes := []rune(strings.ToLower(text))
	canSliceOrig := len(matchRunes) == len(origRunes)

	var matches []Match
	cats := make(map[string]bool)
	bestAction := ""
	bestRank := 0
	type span struct{ start, end int }
	var redactSpans []span

	cur := m.root
	for idx, ch := range matchRunes {
		for cur != m.root && cur.next[ch] == nil {
			cur = cur.fail
		}
		if nxt := cur.next[ch]; nxt != nil {
			cur = nxt
		}
		if len(cur.output) == 0 {
			continue
		}
		for _, rule := range cur.output {
			wLen := len([]rune(strings.ToLower(strings.TrimSpace(rule.Word))))
			start := idx - wLen + 1
			if start < 0 {
				start = 0
			}
			end := idx + 1
			matches = append(matches, Match{
				Word:     rule.Word,
				Category: rule.Category,
				Action:   rule.Action,
				Start:    start,
				End:      end,
			})
			cats[rule.Category] = true
			if rank := actionRank(rule.Action); rank > bestRank {
				bestRank = rank
				bestAction = rule.Action
			}
			if rule.Action == "redact" {
				redactSpans = append(redactSpans, span{start: start, end: end})
			}
		}
	}

	if len(matches) == 0 {
		return Result{Redacted: text}
	}

	res := Result{
		Blocked:    bestAction == "block",
		Action:     bestAction,
		Matches:    matches,
		Categories: cats,
		Redacted:   text,
	}

	if len(redactSpans) > 0 {
		slices.SortFunc(redactSpans, func(a, b span) int {
			if a.start != b.start {
				return a.start - b.start
			}
			return b.end - a.end
		})
		merged := make([]span, 0, len(redactSpans))
		for _, sp := range redactSpans {
			if len(merged) == 0 || sp.start > merged[len(merged)-1].end {
				merged = append(merged, sp)
			} else if sp.end > merged[len(merged)-1].end {
				merged[len(merged)-1].end = sp.end
			}
		}
		src := origRunes
		if !canSliceOrig {
			src = matchRunes
		}
		var b strings.Builder
		cursor := 0
		for _, sp := range merged {
			if sp.start > cursor {
				b.WriteString(string(src[cursor:sp.start]))
			}
			b.WriteString("***")
			if sp.end > cursor {
				cursor = sp.end
			}
		}
		if cursor < len(src) {
			b.WriteString(string(src[cursor:]))
		}
		res.Redacted = b.String()
	}

	return res
}
