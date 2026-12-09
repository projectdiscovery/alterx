package patternmining

import (
	"fmt"
	"math/rand"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParallelEachKeepsItemOrder(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(0))
	for _, procs := range []int{1, 2, 3, 8} {
		runtime.GOMAXPROCS(procs)
		for _, n := range []int{0, 1, 5, 16*procs - 1, 16 * procs, 16*procs*3 + 7} {
			r := rand.New(rand.NewSource(int64(procs*1000 + n)))
			items := make([]int, n)
			delays := make([]time.Duration, n)
			for i := range items {
				items[i] = i
				delays[i] = time.Duration(r.Intn(200)) * time.Microsecond
			}
			got := []int{}
			parallelEach(items, func(i int) int {
				time.Sleep(delays[i])
				return i
			}, func(i int) { got = append(got, i) })
			require.Equal(t, items, got, "GOMAXPROCS %d, %d items", procs, n)
		}
	}
}

// sequentialMine is Mine without its own parallelEach calls: the phase 1
// closures and the n-grams are mined one after another, and the first rule
// found for a pattern wins. At GOMAXPROCS 1 the parallelEach in ngramRules
// has one worker, so nothing runs concurrently. Unlike Mine, it also counts
// the closures whose pattern already has a rule.
func sequentialMine(opts *Options) *Result {
	m := NewMiner(opts)
	hosts := m.validateDomains()
	m.buildDistanceTable(hosts)
	meta := map[string]map[string]interface{}{}
	add := func(rules []rule) {
		for _, r := range rules {
			if _, ok := meta[r.pattern]; !ok {
				meta[r.pattern] = r.meta
			}
		}
	}
	for k := opts.MinDistance; k <= opts.MaxDistance; k++ {
		for _, closure := range m.editClosures(hosts, k) {
			add(m.closureRule(closure, k))
		}
	}
	for _, ngram := range m.generateNgrams(opts.NgramsLimit) {
		add(m.ngramRules(hosts, ngram))
	}
	patterns := make([]string, 0, len(meta))
	for p := range meta {
		patterns = append(patterns, p)
	}
	slices.Sort(patterns)
	return &Result{Patterns: patterns, Metadata: meta}
}

func TestMineMatchesSequentialOrder(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	words := []string{"api", "dev", "prod", "stage", "web", "mail", "vpn", "app", "cdn", "db"}
	var domains []string
	for range 300 {
		host := words[r.Intn(len(words))]
		if r.Intn(2) == 0 {
			host += fmt.Sprint(r.Intn(20))
		}
		if r.Intn(2) == 0 {
			host += "-" + words[r.Intn(len(words))]
		}
		if r.Intn(3) == 0 {
			host += "." + words[r.Intn(len(words))]
		}
		domains = append(domains, host+".example.com")
	}
	opts := func() *Options {
		return &Options{Domains: domains, Target: "example.com", MinDistance: 2, MaxDistance: 6,
			PatternThreshold: 500, QualityRatio: 25, MaxLength: 1000}
	}

	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	want := sequentialMine(opts())
	require.Greater(t, len(want.Patterns), 16*8, "input should yield more rules than one batch")

	for _, procs := range []int{1, 2, 8} {
		runtime.GOMAXPROCS(procs)
		got, err := NewMiner(opts()).Mine()
		require.NoError(t, err)
		require.Equal(t, want.Patterns, got.Patterns, "GOMAXPROCS %d", procs)
		require.Equal(t, want.Metadata, got.Metadata, "GOMAXPROCS %d", procs)
	}
}
