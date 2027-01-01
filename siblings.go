package alterx

import (
	"cmp"
	"context"
	_ "embed"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

//go:embed siblings.txt
var defaultSiblingsBin string

// DefaultSiblings maps a label token to the tokens that fill the same slot
// in other names, most common first. It is used with the default patterns.
var DefaultSiblings = parseSiblings(defaultSiblingsBin)

// maxNumberStep bounds how far numbers already in a name are stepped.
// Larger steps found no more names on the recall benchmark.
const maxNumberStep = 3

// maxOwnParts is how many of a root's most frequent parts are tried in each
// part of its names. 100 found slightly more names at 100K guesses but fewer
// at 10K on the recall benchmark.
const maxOwnParts = 50

// maxOtherRootPrefixes bounds the prefixes borrowed from other roots, which
// are tried under every root, so the names grow with roots times this value.
const maxOtherRootPrefixes = 500

var (
	labelSeparator = regexp.MustCompile(`[.-]`)
	digitRun       = regexp.MustCompile(`[0-9]+`)
)

func parseSiblings(data string) map[string][]string {
	siblings := map[string][]string{}
	for _, line := range strings.Split(data, "\n") {
		token, list, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || strings.HasPrefix(token, "#") {
			continue
		}
		siblings[token] = strings.Split(list, ",")
	}
	return siblings
}

// labelParts is the part of a name left of its root, split at dots and
// hyphens so one part can be replaced while keeping the separators.
type labelParts struct {
	parts, separators []string
	root              string
}

func newLabelParts(v *Input) labelParts {
	prefix := strings.TrimSuffix(v.Sub+"."+v.Suffix, "."+v.Root)
	return labelParts{
		parts:      labelSeparator.Split(prefix, -1),
		separators: labelSeparator.FindAllString(prefix, -1),
		root:       v.Root,
	}
}

func (l labelParts) with(i int, part string) string {
	var b strings.Builder
	for j, p := range l.parts {
		if j == i {
			p = part
		}
		b.WriteString(p)
		if j < len(l.separators) {
			b.WriteString(l.separators[j])
		}
	}
	return b.String() + "." + l.root
}

// parents returns the zones between the name and its root, nearest first:
// a.b.c.example.com gives b.c.example.com and c.example.com.
func (l labelParts) parents() []string {
	var zones []string
	for j, sep := range l.separators {
		if sep == "." {
			zones = append(zones, labelParts{parts: l.parts[j+1:], separators: l.separators[j+1:], root: l.root}.with(-1, ""))
		}
	}
	return zones
}

// stepNumber shifts the first number in part by delta, keeping zero padding.
func stepNumber(part string, delta int) (string, bool) {
	loc := digitRun.FindStringIndex(part)
	if loc == nil {
		return "", false
	}
	n, err := strconv.Atoi(part[loc[0]:loc[1]])
	if err != nil || n+delta < 0 {
		return "", false
	}
	digits := strconv.Itoa(n + delta)
	if pad := loc[1] - loc[0] - len(digits); pad > 0 {
		digits = strings.Repeat("0", pad) + digits
	}
	return part[:loc[0]] + digits + part[loc[1]:], true
}

// emitSiblings yields the parent zones of each input, then the names of the
// other input roots under each root, then swaps one part of each input for
// its siblings, the most common sibling first across all inputs, then steps
// numbers by small offsets, then swaps one part for the most frequent parts
// of the same root. It reports false when ctx ends.
func (m *Mutator) emitSiblings(ctx context.Context, results chan<- string) bool {
	return m.walkSiblings(func(name string) bool {
		select {
		case <-ctx.Done():
			return false
		case results <- name:
			return true
		}
	})
}

func (m *Mutator) walkSiblings(yield func(string) bool) bool {
	if m.siblings == nil {
		return true
	}
	inputs := make([]labelParts, 0, len(m.Inputs))
	for _, v := range m.Inputs {
		// Skip inputs without a registrable domain; bare roots stay so own-part
		// expansion can still emit single-label names under them (topPartsByRoot
		// ignores empty parts).
		if v.Root == "" {
			continue
		}
		inputs = append(inputs, newLabelParts(v))
	}
	// Parent zones are few and, on the recall benchmark, the most likely
	// names to exist, so they go first.
	for _, in := range inputs {
		for _, parent := range in.parents() {
			if !yield(parent) {
				return false
			}
		}
	}
	// www.<input> comes next: on the recall benchmark one in 15 such names
	// existed on chaos and one in 30 on holdout, against about one in 300 for
	// the first 10K names overall.
	for _, v := range m.Inputs {
		if v.Root == "" || v.Sub == "www" {
			continue
		}
		host := v.Suffix
		if v.Sub != "" {
			host = v.Sub + "." + v.Suffix
		}
		if !yield("www." + host) {
			return false
		}
	}
	if !m.walkOtherRoots(yield) {
		return false
	}
	for rank, more := 0, true; more; rank++ {
		more = false
		for _, in := range inputs {
			for i, part := range in.parts {
				list := m.siblings[part]
				if rank >= len(list) {
					continue
				}
				more = true
				if !yield(in.with(i, list[rank])) {
					return false
				}
			}
		}
	}
	for step := 1; step <= maxNumberStep; step++ {
		for _, delta := range []int{step, -step} {
			for _, in := range inputs {
				for i, part := range in.parts {
					if stepped, ok := stepNumber(part, delta); ok && !yield(in.with(i, stepped)) {
						return false
					}
				}
			}
		}
	}
	own := topPartsByRoot(inputs, maxOwnParts)
	for rank := range maxOwnParts {
		for _, in := range inputs {
			parts := own[in.root]
			if rank >= len(parts) {
				continue
			}
			for i, part := range in.parts {
				if part != parts[rank] && !yield(in.with(i, parts[rank])) {
					return false
				}
			}
		}
	}
	return true
}

// topPartsByRoot returns, for each root, its n parts used by the most names.
func topPartsByRoot(inputs []labelParts, n int) map[string][]string {
	names := map[string]map[string]int{}
	for _, in := range inputs {
		if names[in.root] == nil {
			names[in.root] = map[string]int{}
		}
		for _, part := range slices.Compact(slices.Sorted(slices.Values(in.parts))) {
			if part == "" {
				continue
			}
			names[in.root][part]++
		}
	}
	top := make(map[string][]string, len(names))
	for root, counts := range names {
		parts := slices.SortedFunc(maps.Keys(counts), func(a, b string) int {
			return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b))
		})
		top[root] = parts[:min(n, len(parts))]
	}
	return top
}

// walkOtherRoots yields, under each root, the prefixes the other roots of the
// input have and it lacks. Several roots in one input usually belong to one
// organisation, which reuses names across its roots; on the recall benchmark
// this also gained a little on roots of unrelated organisations.
func (m *Mutator) walkOtherRoots(yield func(string) bool) bool {
	byRoot := map[string]map[string]bool{}
	rootsOf := map[string]int{}
	var prefixes []string
	for _, v := range m.Inputs {
		prefix := strings.TrimSuffix(v.Sub+"."+v.Suffix, "."+v.Root)
		if v.Root == "" || v.Sub == "" || prefix == "" {
			continue
		}
		if byRoot[v.Root] == nil {
			byRoot[v.Root] = map[string]bool{}
		}
		if byRoot[v.Root][prefix] {
			continue
		}
		byRoot[v.Root][prefix] = true
		if rootsOf[prefix] == 0 {
			prefixes = append(prefixes, prefix)
		}
		rootsOf[prefix]++
	}
	if len(byRoot) < 2 {
		return true
	}
	// Prefixes shared by more roots first; the cap keeps the names to roots
	// times maxOtherRootPrefixes however many prefixes the input has.
	slices.SortStableFunc(prefixes, func(a, b string) int { return cmp.Compare(rootsOf[b], rootsOf[a]) })
	prefixes = prefixes[:min(maxOtherRootPrefixes, len(prefixes))]
	for _, root := range slices.Sorted(maps.Keys(byRoot)) {
		for _, prefix := range prefixes {
			if !byRoot[root][prefix] && !yield(prefix+"."+root) {
				return false
			}
		}
	}
	return true
}
