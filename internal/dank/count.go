package dank

// CountWords returns how many distinct names of 1 to 256 bytes regex matches,
// as NewDankEncoder(regex, 256).NumWords(1, 256) does, but stops at limit and
// returns limit once it is reached. Building the DFA for a rule that matches
// billions of names took most of the mining time, while callers only need to
// know whether the count stays under a threshold.
//
// It parses regex exactly like fromRegex. A part that reaches the limit lets
// the whole regex reach it, since concatenation with a non-empty set,
// alternation and ? never shrink a set.
func CountWords(regex string, limit int) int {
	words, ok := expand(preprocessRegex(regex), limit+1)
	if !ok {
		return limit
	}
	n := 0
	for w := range words {
		if w != "" && len(w) <= 256 {
			n++
		}
	}
	return min(n, limit)
}

// expand returns the set of strings pattern matches, or false once it holds
// more than max strings or the pattern repeats (* or +).
func expand(pattern string, max int) (map[string]struct{}, bool) {
	switch {
	case pattern == "":
		return map[string]struct{}{"": {}}, true
	case len(pattern) == 1:
		return map[string]struct{}{pattern: {}}, true
	case len(pattern) == 2 && pattern[0] == '\\':
		return map[string]struct{}{pattern[1:]: {}}, true
	}

	optionPos, concatPos, depth := -1, -1, 0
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
		return nil, false
	}
	if pattern[0] == '(' && pattern[len(pattern)-1] == ')' {
		return expand(pattern[1:len(pattern)-1], max)
	}
	return nil, false
}
