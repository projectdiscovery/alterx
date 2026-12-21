package alterx

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/projectdiscovery/alterx/internal/patternmining"
	"github.com/stretchr/testify/require"
)

func TestGroupByRootDomain(t *testing.T) {
	roots, groups, skipped := groupByRootDomain([]string{"a.example.com", "", "localhost", "x.example.org", "b.example.com"})
	require.Equal(t, []string{"example.com", "example.org"}, roots)
	require.Equal(t, []string{"a.example.com", "b.example.com"}, groups["example.com"])
	require.Equal(t, []string{"localhost"}, skipped)
}

func TestDomainsWithoutRoot(t *testing.T) {
	_, err := New(&Options{Mode: "discover", Domains: []string{"localhost", "co.uk"}})
	require.Error(t, err)

	m, err := New(&Options{Mode: "both", Domains: []string{"api.example.com", "localhost"}, Limit: 5})
	require.NoError(t, err)
	require.Len(t, m.miners, 1)
	var got []string
	for sub := range m.Execute(t.Context()) {
		got = append(got, sub)
	}
	require.NotEmpty(t, got)
}

func TestSaveRulesKeepsMinedRoots(t *testing.T) {
	m, err := New(&Options{
		Mode: "discover",
		Domains: []string{
			"api-prod-1.example.com", "api-prod-2.example.com", "api-dev-1.example.com",
			"x.example.org",
		},
		MaxSize:     math.MaxInt,
		MinDistance: 1,
		MaxDistance: 3,
	})
	require.NoError(t, err)
	for range m.Execute(t.Context()) {
	}
	m.miners[1].result = nil

	rules := filepath.Join(t.TempDir(), "rules.json")
	require.ErrorContains(t, m.SaveRules(rules), "example.org")
	saved := savedPatterns(t, rules)
	require.ElementsMatch(t, m.miners[0].result.Patterns, saved)
}

func TestDiscoverMinesEachRootDomain(t *testing.T) {
	m, err := New(&Options{
		Mode: "discover",
		Domains: []string{
			"api-prod-1.example.com", "api-prod-2.example.com", "api-dev-1.example.com",
			"web-prod-1.example.org", "web-prod-2.example.org", "web-dev-1.example.org",
		},
		MaxSize:     math.MaxInt,
		MinDistance: 1,
		MaxDistance: 3,
	})
	require.NoError(t, err)
	require.Len(t, m.miners, 2)

	for sub := range m.Execute(t.Context()) {
		require.True(t, strings.HasSuffix(sub, ".example.com") || strings.HasSuffix(sub, ".example.org"), sub)
	}
	for _, rm := range m.miners {
		require.NotNil(t, rm.result, rm.root)
		require.NotEmpty(t, rm.result.Patterns, rm.root)
		for _, pattern := range rm.result.Patterns {
			require.True(t, strings.HasSuffix(pattern, "."+rm.root), "pattern %q mined for %s", pattern, rm.root)
		}
	}

	// All roots go to the one file named, as before mining went per root.
	rules := filepath.Join(t.TempDir(), "rules.json")
	require.NoError(t, m.SaveRules(rules))
	saved := savedPatterns(t, rules)
	require.ElementsMatch(t, slices.Concat(m.miners[0].result.Patterns, m.miners[1].result.Patterns), saved)
}

func savedPatterns(t *testing.T, file string) []string {
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	var rules patternmining.RulesOutput
	require.NoError(t, json.Unmarshal(data, &rules))
	var patterns []string
	for _, step := range rules.Steps {
		for _, entry := range step.Entries {
			patterns = append(patterns, entry.Pattern)
		}
	}
	return patterns
}
