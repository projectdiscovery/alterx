package alterx

import (
	"math"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRuleLabels(t *testing.T) {
	for rule, want := range map[string]string{
		"api-(dev|prod)-[0-9].example.com": "api-(dev|prod)-[0-9]",
		"(a|b).dev.example.co.uk":          "(a|b).dev",
		"api.example.com":                  "api",
		"(*|api)(1)?.example.com":          "(*|api)(1)?",
	} {
		got, ok := ruleLabels(rule)
		require.True(t, ok, rule)
		require.Equal(t, want, got, rule)
	}
	for _, rule := range []string{"example.com", "(a|b)", "a(b.example.com", "(a|b).localhost", "[(].example.com"} {
		_, ok := ruleLabels(rule)
		require.False(t, ok, rule)
	}
}

func TestLoadRulesUnderOtherRoots(t *testing.T) {
	mined, err := New(&Options{
		Mode:        "discover",
		Domains:     []string{"api-prod-1.example.com", "api-prod-2.example.com", "api-dev-1.example.com"},
		MaxSize:     math.MaxInt,
		MinDistance: 1,
		MaxDistance: 3,
	})
	require.NoError(t, err)
	for range mined.Execute(t.Context()) {
	}
	file := filepath.Join(t.TempDir(), "rules.json")
	require.NoError(t, mined.SaveRules(file))

	rules, err := LoadRules(file)
	require.NoError(t, err)
	require.ElementsMatch(t, mined.miners[0].result.Patterns, rules)

	m, err := New(&Options{
		Mode:    "discover",
		Domains: []string{"www.example.org", "www.example.net"},
		MaxSize: math.MaxInt,
		Rules:   rules,
	})
	require.NoError(t, err)
	got := map[string]bool{}
	for sub := range m.Execute(t.Context()) {
		got[sub] = true
	}
	for _, name := range []string{"api-prod-1.example.org", "api-dev-1.example.net"} {
		require.True(t, got[name], name)
	}
	// Overlapping rules emit some names twice, so the estimate is an upper bound.
	require.GreaterOrEqual(t, m.EstimateCount(), len(got))
}

func TestLoadRulesNeedMining(t *testing.T) {
	_, err := New(&Options{Mode: "default", Domains: []string{"www.example.org"}, Rules: []string{"api.example.com"}})
	require.ErrorContains(t, err, "mode")
}
