package alterx

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/net/publicsuffix"
)

// recallBudgets are guess budgets per root domain. Only the first N names
// count, so output order matters as much as what is generated.
var recallBudgets = []int{10_000, 100_000}

const (
	recallDir = "testdata/recall"
	// recallTolerance absorbs the small run-to-run variation of map
	// iteration order in the generators.
	recallTolerance = 0.005
)

// TestRecall hides half of the names of each root domain in a fixed Chaos
// sample, generates from the other half, and checks the share of hidden names
// found within each budget against the committed baseline. No DNS is used.
// Mining makes it slow, so it runs only with ALTERX_RECALL=1, or
// ALTERX_RECALL=holdout for the larger set that tuning never looks at. Add
// ALTERX_RECALL_UPDATE=1 to write a new baseline after improving recall.
func TestRecall(t *testing.T) {
	set := recallSet(t, "ALTERX_RECALL")
	groups := loadRecallDataset(t, filepath.Join(recallDir, set+".txt.gz"))

	hits := make([]int, len(recallBudgets))
	hidden := 0
	for _, root := range sortedKeys(groups) {
		known, unseen := splitKnownHidden(groups[root])
		hidden += len(unseen)
		for i, n := range recallHits(t, known, unseen) {
			hits[i] += n
		}
	}

	got := map[string]float64{}
	for i, budget := range recallBudgets {
		got[strconv.Itoa(budget)] = math.Round(float64(hits[i])/float64(hidden)*1e4) / 1e4
	}
	t.Logf("recall over %d roots, %d hidden names: %v", len(groups), hidden, got)

	baselinePath := filepath.Join(recallDir, set+".baseline.json")
	if os.Getenv("ALTERX_RECALL_UPDATE") != "" {
		data, err := json.MarshalIndent(got, "", "  ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(baselinePath, append(data, '\n'), 0o644))
		return
	}
	data, err := os.ReadFile(baselinePath)
	if errors.Is(err, fs.ErrNotExist) {
		t.Logf("no %s yet, nothing to compare", baselinePath)
		return
	}
	require.NoError(t, err)
	var want map[string]float64
	require.NoError(t, json.Unmarshal(data, &want))
	for budget, base := range want {
		require.GreaterOrEqual(t, got[budget], base-recallTolerance, "recall at %s names dropped below the baseline", budget)
	}
}

// TestRecallRounds reports cumulative recall over feedback rounds: each round
// adds the hidden names found so far to the inputs and skips every name already
// guessed, as -exclude does. It only reports. Run it with ALTERX_RECALL_ROUNDS=1
// or ALTERX_RECALL_ROUNDS=holdout.
func TestRecallRounds(t *testing.T) {
	set := recallSet(t, "ALTERX_RECALL_ROUNDS")
	groups := loadRecallDataset(t, filepath.Join(recallDir, set+".txt.gz"))
	const rounds = 3
	for _, budget := range recallBudgets {
		found := make([]int, rounds)
		hidden := 0
		for _, root := range sortedKeys(groups) {
			known, unseen := splitKnownHidden(groups[root])
			hidden += len(unseen)
			for r, n := range roundHits(t, known, unseen, budget, rounds) {
				found[r] += n
			}
		}
		for r, n := range found {
			t.Logf("%d guesses per round, after round %d: recall %.4f", budget, r+1, float64(n)/float64(hidden))
		}
	}
}

// roundHits returns the cumulative hidden names found after each round.
func roundHits(t *testing.T, known []string, hidden map[string]struct{}, budget, rounds int) []int {
	inputs := slices.Clone(known)
	tried := map[string]struct{}{}
	for _, name := range known {
		tried[name] = struct{}{}
	}
	found := make([]int, rounds)
	total := 0
	for r := range rounds {
		m, err := New(&Options{Domains: inputs, Mode: "both", MaxSize: math.MaxInt})
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(context.Background())
		emitted := 0
		for name := range m.Execute(ctx) {
			// Names already buffered when cancel runs still arrive; drain
			// them without counting past the budget.
			if emitted == budget {
				continue
			}
			if _, ok := tried[name]; ok {
				continue
			}
			tried[name] = struct{}{}
			emitted++
			if _, ok := hidden[name]; ok {
				inputs = append(inputs, name)
				total++
			}
			if emitted == budget {
				cancel()
			}
		}
		cancel()
		found[r] = total
	}
	return found
}

// recallSet returns the dataset named by env, where 1 means the default set,
// and skips the test when env is unset.
func recallSet(t *testing.T, env string) string {
	switch v := os.Getenv(env); v {
	case "":
		t.Skipf("set %s=1 to run the recall benchmark", env)
	case "1":
		return "chaos"
	default:
		return v
	}
	return ""
}

// recallHits returns how many hidden names appear within each budget.
func recallHits(t *testing.T, known []string, hidden map[string]struct{}) []int {
	maxBudget := recallBudgets[len(recallBudgets)-1]
	m, err := New(&Options{Domains: known, Mode: "both", MaxSize: math.MaxInt})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	inputs := make(map[string]struct{}, len(known))
	for _, name := range known {
		inputs[name] = struct{}{}
	}
	hits := make([]int, len(recallBudgets))
	emitted := 0
	for name := range m.Execute(ctx) {
		if _, ok := inputs[name]; ok {
			continue
		}
		emitted++
		if _, ok := hidden[name]; ok {
			for i, budget := range recallBudgets {
				if emitted <= budget {
					hits[i]++
				}
			}
		}
		if emitted == maxBudget {
			cancel()
		}
	}
	return hits
}

// splitKnownHidden splits names by hash, so the split is the same on every
// run and does not shift when other roots change.
func splitKnownHidden(names []string) ([]string, map[string]struct{}) {
	var known []string
	hidden := map[string]struct{}{}
	for _, name := range names {
		h := fnv.New32a()
		_, _ = h.Write([]byte(name))
		if h.Sum32()%2 == 0 {
			known = append(known, name)
		} else {
			hidden[name] = struct{}{}
		}
	}
	return known, hidden
}

func loadRecallDataset(t *testing.T, path string) map[string][]string {
	f, err := os.Open(path)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	require.NoError(t, err)
	groups := map[string][]string{}
	scanner := bufio.NewScanner(gz)
	for scanner.Scan() {
		name := scanner.Text()
		root, err := publicsuffix.EffectiveTLDPlusOne(name)
		require.NoError(t, err, fmt.Sprintf("dataset name %q", name))
		groups[root] = append(groups[root], name)
	}
	require.NoError(t, scanner.Err())
	return groups
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
