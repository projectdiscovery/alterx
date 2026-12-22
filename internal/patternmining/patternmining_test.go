package patternmining

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// cancelAfter cancels once Err has been called remain times.
type cancelAfter struct {
	context.Context
	cancel context.CancelFunc
	remain atomic.Int32
}

func (c *cancelAfter) Err() error {
	if c.remain.Add(-1) == 0 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestGenerateFromPatterns(t *testing.T) {
	domains := []string{
		"api-prod-1.example.com",
		"api-prod-2.example.com",
		"api-prod-3.example.com",
	}
	miner := NewMiner(&Options{
		Domains:          domains,
		Target:           "example.com",
		MinDistance:      1,
		MaxDistance:      3,
		PatternThreshold: 50,
		QualityRatio:     25,
		MaxLength:        100,
	})

	res, err := miner.Mine()
	require.NoError(t, err)
	require.NotEmpty(t, res.Patterns)

	results := miner.GenerateFromPatterns(res.Patterns)
	require.NotEmpty(t, results)
}

func TestGenerateFromPatterns_MixedLengths(t *testing.T) {
	miner := NewMiner(&Options{Target: "example.com"})

	results := miner.GenerateFromPatterns([]string{"(api|mail|translate)(-lb)?.example.com"})
	require.ElementsMatch(t, []string{
		"api.example.com", "api-lb.example.com",
		"mail.example.com", "mail-lb.example.com",
		"translate.example.com", "translate-lb.example.com",
	}, results)
}

func TestEstimateCount_MatchesMixedLengthGeneration(t *testing.T) {
	miner := NewMiner(&Options{Target: "example.com"})
	pattern := "(api|mail|translate)(-lb)?.example.com"

	require.EqualValues(t, len(miner.GenerateFromPatterns([]string{pattern})), miner.EstimateCount([]string{pattern}))
}

func TestEstimateCount_CappedByPatternThreshold(t *testing.T) {
	miner := NewMiner(&Options{Target: "example.com", PatternThreshold: 4})

	require.EqualValues(t, 4, miner.EstimateCount([]string{"(api|mail|translate)(-lb)?.example.com"}))
}

func TestEstimateCount_SaturatesSum(t *testing.T) {
	miner := NewMiner(&Options{Target: "example.com"})
	huge := strings.Repeat("(a|b)", 35) + "." + strings.Repeat("(a|b)", 35) + ".example.com"

	require.EqualValues(t, math.MaxInt64, miner.EstimateCount([]string{huge, huge}))
}

func TestGenerateFromPatterns_SkipsOverlongLabels(t *testing.T) {
	miner := NewMiner(&Options{Target: "example.com"})
	long := strings.Repeat("a", 40)

	results := miner.GenerateFromPatterns([]string{"(" + long + "|b)(-" + long + ")?.example.com"})
	require.ElementsMatch(t, []string{
		long + ".example.com", "b.example.com", "b-" + long + ".example.com",
	}, results)
}

func TestGenerateFromPatternsWithContext_Cancelled(t *testing.T) {
	miner := NewMiner(&Options{
		Target:           "example.com",
		PatternThreshold: 50,
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	patterns := []string{
		"(api|dev).example.com",
	}

	results := miner.GenerateFromPatternsWithContext(ctx, patterns)
	require.Empty(t, results)
}

func TestGenerateFromPatternsWithContext_Timeout(t *testing.T) {
	miner := NewMiner(&Options{
		Target:           "example.com",
		PatternThreshold: 500,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Nanosecond)
	defer cancel()
	<-ctx.Done()

	patterns := []string{
		"(api|dev).example.com",
	}

	results := miner.GenerateFromPatternsWithContext(ctx, patterns)
	require.Empty(t, results)
}

func TestGenerateFromPatternsWithContext_CancelsDuringWalk(t *testing.T) {
	miner := NewMiner(&Options{
		Target:           "example.com",
		PatternThreshold: 0,
	})
	parent, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ctx := &cancelAfter{Context: parent, cancel: cancel}
	// The miner and the encoder each check once before the walk.
	ctx.remain.Store(6)

	done := make(chan []string, 1)
	go func() {
		done <- miner.GenerateFromPatternsWithContext(ctx, []string{"[a-z][a-z][a-z][a-z][a-z].example.com"})
	}()
	select {
	case results := <-done:
		require.Less(t, len(results), 1000)
	case <-time.After(3 * time.Second):
		t.Fatal("pattern generation kept running after cancel")
	}
}

func TestGenerateFromPatterns_ThresholdLimit(t *testing.T) {
	// Pattern with multiple choices
	miner := NewMiner(&Options{
		Target:           "example.com",
		PatternThreshold: 3,
	})

	patterns := []string{
		"(a|b|c|d|e).example.com",
	}

	results := miner.GenerateFromPatterns(patterns)
	require.NotEmpty(t, results)
	require.LessOrEqual(t, len(results), 3)
}

// numberedMiner returns a Miner over api1.example.com to api30.example.com,
// ready to mine closures.
func numberedMiner() (*Miner, []string) {
	domains := make([]string, 0, 30)
	for i := 1; i <= 30; i++ {
		domains = append(domains, fmt.Sprintf("api%d.example.com", i))
	}

	miner := NewMiner(&Options{Domains: domains, Target: "example.com", MinDistance: 2, MaxDistance: 6,
		PatternThreshold: 500, QualityRatio: 25, MaxLength: 1000, NgramsLimit: 0})
	hosts := miner.validateDomains()
	miner.buildDistanceTable(hosts)

	return miner, hosts
}

// Mine keeps the first rule found for a pattern, so a closure whose pattern
// already has a rule must not be counted again.
func TestClosureRuleSkipsKnownPattern(t *testing.T) {
	t.Parallel()

	miner, hosts := numberedMiner()
	rules := miner.closureRule(hosts, 2)
	require.Len(t, rules, 1, "the closure of all hosts should make a good rule")

	miner.rules = map[string]map[string]any{rules[0].pattern: rules[0].meta}
	require.Empty(t, miner.closureRule(hosts, 2))
}

func TestNgramRulesSkipsKnownClosurePatterns(t *testing.T) {
	t.Parallel()

	miner, hosts := numberedMiner()
	miner.rules = map[string]map[string]any{}

	var prefixRules []rule

	for _, found := range miner.ngramRules(hosts, "ap") {
		if _, fromClosure := found.meta["k"]; fromClosure {
			miner.rules[found.pattern] = found.meta
		} else {
			prefixRules = append(prefixRules, found)
		}
	}

	require.NotEmpty(t, miner.rules, "the prefix group should have closures that make good rules")

	require.Equal(t, prefixRules, miner.ngramRules(hosts, "ap"))
}

func TestLoadRulesDensestFirst(t *testing.T) {
	file := filepath.Join(t.TempDir(), "rules.json")
	require.NoError(t, os.WriteFile(file, []byte(`{"steps":[
		{"step":"no_prefix","entries":[
			{"pattern":"loose[0-9].example.com","meta":{"mode":"no_prefix","cluster_size":2,"nwords":10}},
			{"pattern":"nometa.example.com"}]},
		null,
		{"step":"ngram","entries":[
			{"pattern":"tight-(a|b).example.com","meta":{"mode":"ngram","cluster_size":2,"nwords":2}},
			null]}]}`), 0o600))

	rules, err := LoadRules(file)
	require.NoError(t, err)
	require.Equal(t, []string{"tight-(a|b).example.com", "loose[0-9].example.com", "nometa.example.com"}, rules)

	require.NoError(t, os.WriteFile(file, []byte("not json"), 0o600))
	_, err = LoadRules(file)
	require.ErrorContains(t, err, file)
}

func TestLoadRulesRanksAcrossFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, pattern string, size, nwords int) string {
		file := filepath.Join(dir, name)
		data := fmt.Sprintf(`{"steps":[{"step":"no_prefix","entries":[{"pattern":%q,"meta":{"mode":"no_prefix","cluster_size":%d,"nwords":%d}}]}]}`, pattern, size, nwords)
		require.NoError(t, os.WriteFile(file, []byte(data), 0o600))
		return file
	}
	loose := write("a.json", "loose[0-9].example.com", 2, 10)
	tight := write("b.json", "tight-(a|b).example.org", 2, 2)
	tie := write("c.json", "tie[0-9].example.net", 2, 10)

	rules, err := LoadRules(loose, tight, tie)
	require.NoError(t, err)
	require.Equal(t, []string{"tight-(a|b).example.org", "loose[0-9].example.com", "tie[0-9].example.net"}, rules)
}

func TestValidPatternUsesGeneratorParser(t *testing.T) {
	require.False(t, ValidPattern("[(]"))
	require.True(t, ValidPattern("(*|api)(1)?"))
}
