package dank

// maxName is the longest name NumWords(1, 256) counts.
const maxName = 256

// CountWords returns how many distinct names of 1 to 256 bytes regex matches,
// as NewDankEncoder(regex, 256).NumWords(1, 256) does, but stops at limit and
// returns limit once it is reached. Building the DFA for a rule that matches
// billions of names took most of the mining time, while callers only need to
// know whether the count stays under a threshold.
//
// It parses regex exactly like fromRegex. Every part is expanded only to the
// names it can still complete within 256 bytes: the budget of a part is 256
// minus the shortest strings of the parts around it. A part that holds more
// than limit such names therefore lets the whole regex reach limit, since
// each of them completes to a different name with the shortest strings of the
// other parts. Longer names are never held, so a pattern that can produce
// them is counted without the DFA too.
func CountWords(regex string, limit int) int {
	pattern := preprocessRegex(regex)
	shortest, ok := minLen(pattern)
	if !ok {
		return int(min(NewDankEncoder(regex, maxName).NumWords(1, maxName), int64(limit)))
	}
	if shortest > maxName {
		return 0
	}
	words, ok := expand(pattern, limit+1, maxName)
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

// minLen returns the length of the shortest string pattern matches, or false
// if it cannot be parsed. A repeat of strings longer than 256 bytes has no
// shortest string within the bound; callers compare the result with 256.
func minLen(pattern string) (int, bool) {
	switch {
	case len(pattern) <= 1:
		return len(pattern), true
	case len(pattern) == 2 && pattern[0] == '\\':
		return 1, true
	}
	optionPos, concatPos := split(pattern)
	switch {
	case optionPos >= 0:
		left, ok := minLen(pattern[:optionPos])
		right, ok2 := minLen(pattern[optionPos+1:])
		return min(left, right), ok && ok2
	case concatPos > 0:
		left, ok := minLen(pattern[:concatPos])
		right, ok2 := minLen(pattern[concatPos:])
		return left + right, ok && ok2
	}
	switch pattern[len(pattern)-1] {
	case '?', '*':
		_, ok := minLen(pattern[:len(pattern)-1])
		return 0, ok
	case '+':
		return minLen(pattern[:len(pattern)-1])
	}
	if pattern[0] == '(' && pattern[len(pattern)-1] == ')' {
		return minLen(pattern[1 : len(pattern)-1])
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

// expand returns the strings of at most budget bytes pattern matches, or false
// once it holds more than max of them. A repeat (* or +) holds every
// concatenation of its strings within the budget, which stays small only for
// a few short strings.
func expand(pattern string, max, budget int) (map[string]struct{}, bool) {
	if budget < 0 {
		return map[string]struct{}{}, true
	}
	switch {
	case pattern == "":
		return map[string]struct{}{"": {}}, true
	case len(pattern) == 1:
		return fit(map[string]struct{}{pattern: {}}, budget), true
	case len(pattern) == 2 && pattern[0] == '\\':
		return fit(map[string]struct{}{pattern[1:]: {}}, budget), true
	}

	optionPos, concatPos := split(pattern)

	switch {
	case optionPos >= 0:
		left, ok := expand(pattern[:optionPos], max, budget)
		if !ok {
			return nil, false
		}
		right, ok := expand(pattern[optionPos+1:], max, budget)
		if !ok {
			return nil, false
		}
		for w := range right {
			left[w] = struct{}{}
		}
		return left, len(left) <= max
	case concatPos > 0:
		leftPattern, rightPattern := pattern[:concatPos], pattern[concatPos:]
		leftMin, ok := minLen(leftPattern)
		if !ok {
			return nil, false
		}
		rightMin, ok := minLen(rightPattern)
		if !ok {
			return nil, false
		}
		if leftMin+rightMin > budget {
			return map[string]struct{}{}, true
		}
		left, ok := expand(leftPattern, max, budget-rightMin)
		if !ok {
			return nil, false
		}
		right, ok := expand(rightPattern, max, budget-leftMin)
		if !ok {
			return nil, false
		}
		out := make(map[string]struct{}, min(len(left)*len(right), max+1))
		for l := range left {
			for r := range right {
				if len(l)+len(r) > budget {
					continue
				}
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
		inner, ok := expand(pattern[:len(pattern)-1], max, budget)
		if !ok {
			return nil, false
		}
		inner[""] = struct{}{}
		return inner, len(inner) <= max
	case '*', '+':
		inner, ok := expand(pattern[:len(pattern)-1], max, budget)
		if !ok {
			return nil, false
		}
		return repeat(inner, pattern[len(pattern)-1] == '*', max, budget)
	}
	if pattern[0] == '(' && pattern[len(pattern)-1] == ')' {
		return expand(pattern[1:len(pattern)-1], max, budget)
	}
	return nil, false
}

// fit drops the strings of set longer than budget bytes.
func fit(set map[string]struct{}, budget int) map[string]struct{} {
	for w := range set {
		if len(w) > budget {
			delete(set, w)
		}
	}
	return set
}

// repeat returns every concatenation of one or more strings of set, up to
// budget bytes, plus the empty string when orEmpty is set. Longer strings can
// never shrink back under the budget, so they are dropped.
func repeat(set map[string]struct{}, orEmpty bool, max, budget int) (map[string]struct{}, bool) {
	unit := make([]string, 0, len(set))
	for w := range set {
		if w != "" && len(w) <= budget {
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
				if len(f)+len(u) > budget {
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
