package patternmining

import (
	"math/rand"
	"testing"
)

func TestLevenshteinBelow(t *testing.T) {
	plain := func(a, b string) int {
		d := make([][]int, len(a)+1)
		for i := range d {
			d[i] = make([]int, len(b)+1)
			d[i][0] = i
		}
		for j := range d[0] {
			d[0][j] = j
		}
		for i := 1; i <= len(a); i++ {
			for j := 1; j <= len(b); j++ {
				cost := 1
				if a[i-1] == b[j-1] {
					cost = 0
				}
				d[i][j] = min(d[i-1][j]+1, min(d[i][j-1]+1, d[i-1][j-1]+cost))
			}
		}
		return d[len(a)][len(b)]
	}
	word := func(r *rand.Rand) string {
		b := make([]byte, r.Intn(14))
		for i := range b {
			b[i] = "ab.-1"[r.Intn(5)]
		}
		return string(b)
	}
	r := rand.New(rand.NewSource(1))
	var row, prev []int
	for range 20000 {
		a, b, limit := word(r), word(r), 1+r.Intn(8)
		var got int
		got, row, prev = levenshteinBelow(a, b, limit, row, prev)
		if want := min(plain(a, b), limit); got != want {
			t.Fatalf("levenshteinBelow(%q, %q, %d) = %d, want %d", a, b, limit, got, want)
		}
	}
}
