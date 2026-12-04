package dank

// CountWords returns how many distinct names of 1 to 256 bytes regex matches,
// as NewDankEncoder(regex, 256).NumWords(1, 256) does, but stops at limit and
// returns limit once it is reached. Building the DFA for a rule that matches
// billions of names took most of the mining time, while callers only need to
// know whether the count stays under a threshold.
//
// It parses regex exactly like fromRegex. When no name can exceed 256 bytes,
// a part that reaches the limit lets the whole regex reach it, since
// concatenation with a non-empty set, alternation and ? never shrink a set.
// Longer names are not counted, so a pattern that can produce them is counted
// by the DFA instead.
func CountWords(regex string, limit int) int {
	pattern := preprocessRegex(regex)
	if n, ok := maxLen(pattern); !ok || n > 256 {
		return int(min(NewDankEncoder(regex, 256).NumWords(1, 256), int64(limit)))
	}
	words, ok := expand(pattern, limit+1)
	if !ok {
		return limit
	}
	n := 0
	for w := range words {
		if w != "" {
			n++
		}
	}
	return min(n, limit)
}

// maxLen returns the length of the longest string pattern matches, counting a
// repeat as at most 256 bytes as expand does, or false if it cannot be parsed.
func maxLen(pattern string) (int, bool) {
	switch {
	case len(pattern) <= 1:
		return len(pattern), true
	case len(pattern) == 2 && pattern[0] == '\\':
		return 1, true
	}
	optionPos, concatPos := split(pattern)
	switch {
	case optionPos >= 0:
		left, ok := maxLen(pattern[:optionPos])
		right, ok2 := maxLen(pattern[optionPos+1:])
		return max(left, right), ok && ok2
	case concatPos > 0:
		left, ok := maxLen(pattern[:concatPos])
		right, ok2 := maxLen(pattern[concatPos:])
		return left + right, ok && ok2
	}
	switch pattern[len(pattern)-1] {
	case '?':
		return maxLen(pattern[:len(pattern)-1])
	case '*', '+':
		_, ok := maxLen(pattern[:len(pattern)-1])
		return 256, ok
	}
	if pattern[0] == '(' && pattern[len(pattern)-1] == ')' {
		return maxLen(pattern[1 : len(pattern)-1])
	}
	return 0, false
}

// split returns the positions of the rightmost top-level | and of the start
// of the rightmost top-level concatenated part, or -1 for none.
func split(pattern string) (optionPos, concatPos int) {
	optionPos, concatPos = -1, -1
	depth := 0
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			if depth == 0 {
				concatPos = i
			}
			i++
		case '(':
			if depth == 0 {
				concatPos = i
			}
			depth++
		case ')':
			depth--
		case '|':
			if depth == 0 {
				optionPos = i
			}
		case '?', '*', '+':
		default:
			if depth == 0 {
				concatPos = i
			}
		}
	}
	return optionPos, concatPos
}

// expand returns the set of strings pattern matches, or false once it holds
// more than max strings. A repeat (* or +) holds every concatenation of its
// strings up to 256 bytes, which stays small only for a few short strings.
func expand(pattern string, max int) (map[string]struct{}, bool) {
	switch {
	case pattern == "":
		return map[string]struct{}{"": {}}, true
	case len(pattern) == 1:
		return map[string]struct{}{pattern: {}}, true
	case len(pattern) == 2 && pattern[0] == '\\':
		return map[string]struct{}{pattern[1:]: {}}, true
	}

	optionPos, concatPos := split(pattern)

	switch {
	case optionPos >= 0:
		left, ok := expand(pattern[:optionPos], max)
		if !ok {
			return nil, false
		}
		right, ok := expand(pattern[optionPos+1:], max)
		if !ok {
			return nil, false
		}
		for w := range right {
			left[w] = struct{}{}
		}
		return left, len(left) <= max
	case concatPos > 0:
		left, ok := expand(pattern[:concatPos], max)
		if !ok {
			return nil, false
		}
		right, ok := expand(pattern[concatPos:], max)
		if !ok {
			return nil, false
		}
		out := make(map[string]struct{}, min(len(left)*len(right), max+1))
		for l := range left {
			for r := range right {
				out[l+r] = struct{}{}
				if len(out) > max {
					return nil, false
				}
			}
		}
		return out, true
	}

	switch pattern[len(pattern)-1] {
	case '?':
		inner, ok := expand(pattern[:len(pattern)-1], max)
		if !ok {
			return nil, false
		}
		inner[""] = struct{}{}
		return inner, len(inner) <= max
	case '*', '+':
		inner, ok := expand(pattern[:len(pattern)-1], max)
		if !ok {
			return nil, false
		}
		return repeat(inner, pattern[len(pattern)-1] == '*', max)
	}
	if pattern[0] == '(' && pattern[len(pattern)-1] == ')' {
		return expand(pattern[1:len(pattern)-1], max)
	}
	return nil, false
}

// repeat returns every concatenation of one or more strings of set, up to 256
// bytes, plus the empty string when orEmpty is set. Longer strings can never
// shrink back under 256 bytes, so they are dropped.
func repeat(set map[string]struct{}, orEmpty bool, max int) (map[string]struct{}, bool) {
	unit := make([]string, 0, len(set))
	for w := range set {
		if w != "" && len(w) <= 256 {
			unit = append(unit, w)
		}
	}
	out := make(map[string]struct{}, len(unit))
	frontier := unit
	for _, w := range unit {
		out[w] = struct{}{}
	}
	if len(out) > max {
		return nil, false
	}
	for len(frontier) > 0 {
		var next []string
		for _, f := range frontier {
			for _, u := range unit {
				if len(f)+len(u) > 256 {
					continue
				}
				w := f + u
				if _, seen := out[w]; seen {
					continue
				}
				out[w] = struct{}{}
				if len(out) > max {
					return nil, false
				}
				next = append(next, w)
			}
		}
		frontier = next
	}
	if orEmpty {
		out[""] = struct{}{}
	}
	return out, len(out) <= max
}
