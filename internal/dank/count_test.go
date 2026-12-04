package dank

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCountWordsMatchesNumWords(t *testing.T) {
	patterns := []string{
		"a",
		"(api|dev)",
		"(api|dev)?",
		"(a|ab)(c|bc)",
		"web[0-3]",
		"(rescomp)(-[1-2][0-9])(-[1-3][0-9][0-9])",
		"(sr|srwc)(([1-2][0-9])|(-dh))((-1?[1-6]?[0-9]?)|(-a|-b|-c))",
		"\\*(x|y)",
		"((a|b)?(c|d)?)",
		"a+",
		"a*",
		"(a)+",
		"(a|aa)+",
		"(ab)*",
		"x(a|aa)*y",
		"(a|)+",
		"web[0-1]+",
		"[0-9]+",
		"(api|dev)-[0-9]+",
		"(a|b)*",
		// Names over 256 bytes must not count toward the limit.
		"(x|y)(" + strings.Repeat("a", 200) + "|b)(" + strings.Repeat("c", 100) + "|d)",
		"([0-9][0-9])(" + strings.Repeat("e", 255) + "|f)",
		"([0-9][0-9])(" + strings.Repeat("e", 250) + "(g|h)+|f)",
		// Only some names are too long, and many parts could overflow the limit.
		"([0-9][0-9])(" + strings.Repeat("e", 250) + "|f)[0-9]",
		"(a|b)(c|d)(" + strings.Repeat("e", 250) + "|f)",
		"([a-z][a-z])(" + strings.Repeat("e", 254) + "|f)",
		"(" + strings.Repeat("x", 300) + ")+",
		"([0-9][0-9])(" + strings.Repeat("x", 300) + ")+",
		"([0-9][0-9])(" + strings.Repeat("x", 300) + ")*",
		"(a|b)+(c|d)+",
		"(a|b)*(c|d)*[0-9]",
	}
	for _, p := range patterns {
		want := NewDankEncoder(p, 256).NumWords(1, 256)
		for _, limit := range []int{1, 5, 50, 150, 1000, 100000} {
			got := CountWords(p, limit)
			require.EqualValues(t, min(want, int64(limit)), got, "%s at limit %d", p, limit)
		}
	}
}

// randomPattern builds a pattern from short and long literals, groups,
// alternations and repeats, so that some names are over 256 bytes.
func randomPattern(r *rand.Rand, depth int) string {
	var b strings.Builder
	for i, parts := 0, 1+r.Intn(3); i < parts; i++ {
		var part string
		switch k := r.Intn(6); {
		case k < 2:
			part = string(rune('a' + r.Intn(3)))
		case k == 2:
			part = "(" + strings.Repeat("x", 80+r.Intn(120)) + ")"
		case depth > 0:
			options := make([]string, 2+r.Intn(2))
			for j := range options {
				options[j] = randomPattern(r, depth-1)
			}
			part = "(" + strings.Join(options, "|") + ")"
		default:
			part = "[0-2]"
		}
		if !strings.HasPrefix(part, "(x") {
			switch r.Intn(5) {
			case 0:
				part += "?"
			case 1:
				part += "+"
			case 2:
				part += "*"
			}
		}
		b.WriteString(part)
	}
	return b.String()
}

func TestCountWordsMatchesNumWordsOnRandomPatterns(t *testing.T) {
	r := rand.New(rand.NewSource(369))
	for i := 0; i < 120; i++ {
		p := randomPattern(r, 1)
		if len(p) > 350 {
			continue
		}
		want := NewDankEncoder(p, 256).NumWords(1, 256)
		for _, limit := range []int{1, 7, 60, 2000} {
			got := CountWords(p, limit)
			require.EqualValues(t, min(want, int64(limit)), got, "%s at limit %d", p, limit)
		}
	}
}
