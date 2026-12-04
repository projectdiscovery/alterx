package dank

import (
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
	}
	for _, p := range patterns {
		want := NewDankEncoder(p, 256).NumWords(1, 256)
		for _, limit := range []int{1, 5, 50, 150, 1000, 100000} {
			got := CountWords(p, limit)
			require.EqualValues(t, min(want, int64(limit)), got, "%s at limit %d", p, limit)
		}
	}
}
