package patternmining

import (
	"math/rand"
	"slices"
	"testing"
)

func TestLevenshteinBelow(t *testing.T) {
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
		if want := min(plainLevenshtein(a, b), limit); got != want {
			t.Fatalf("levenshteinBelow(%q, %q, %d) = %d, want %d", a, b, limit, got, want)
		}
	}
}

func plainLevenshtein(a, b string) int {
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

// referenceClosures is the editClosures that compared every pair of items.
func referenceClosures(items []string, delta int) [][]string {
	var ret [][]string
	for _, a := range items {
		var r []string
		for _, b := range items {
			if a == b || plainLevenshtein(a, b) < delta {
				r = append(r, b)
			}
		}
		slices.Sort(r)
		if !slices.ContainsFunc(ret, func(s []string) bool { return slices.Equal(s, r) }) {
			ret = append(ret, r)
		}
	}
	return ret
}

func TestEditClosuresMatchReference(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	for round := range 200 {
		seen := map[string]bool{}
		var hosts []string
		for range 5 + r.Intn(60) {
			b := make([]byte, 1+r.Intn(10))
			for i := range b {
				b[i] = "ab-1."[r.Intn(5)]
			}
			if h := string(b); !seen[h] {
				seen[h] = true
				hosts = append(hosts, h)
			}
		}
		slices.Sort(hosts)
		maxDistance := 1 + r.Intn(6)
		m := NewMiner(&Options{MaxDistance: maxDistance})
		m.buildDistanceTable(hosts)
		// A subset, as the per-prefix phase passes.
		subset := hosts
		if round%2 == 1 {
			subset = nil
			for _, h := range hosts {
				if r.Intn(2) == 0 {
					subset = append(subset, h)
				}
			}
		}
		for delta := 0; delta <= maxDistance; delta++ {
			var got [][]string
			for _, c := range m.editClosures(subset, delta) {
				c = slices.Clone(c)
				slices.Sort(c)
				got = append(got, c)
			}
			want := referenceClosures(subset, delta)
			if len(got) != len(want) {
				t.Fatalf("round %d delta %d: %d closures, want %d", round, delta, len(got), len(want))
			}
			for i := range want {
				if !slices.Equal(got[i], want[i]) {
					t.Fatalf("round %d delta %d closure %d = %q, want %q", round, delta, i, got[i], want[i])
				}
			}
		}
	}
}
