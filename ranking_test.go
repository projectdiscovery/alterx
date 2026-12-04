package alterx

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPatternDensity(t *testing.T) {
	require.Equal(t, 0.5, patternDensity(map[string]interface{}{"cluster_size": 2, "nwords": int64(4)}))
	require.Equal(t, 0.0, patternDensity(map[string]interface{}{"cluster_size": 2}))
	require.Equal(t, 0.0, patternDensity(nil))
}

func TestPatternsAreEmittedInOrderAcrossInputs(t *testing.T) {
	m, err := New(&Options{
		Mode:     "default",
		Domains:  []string{"api.scanme.sh", "web.scanme.sh"},
		Patterns: []string{"{{sub}}-x.{{suffix}}", "{{sub}}-y.{{suffix}}"},
		Payloads: map[string][]string{"word": {"unused"}},
		MaxSize:  math.MaxInt,
	})
	require.NoError(t, err)

	var got []string
	for sub := range m.Execute(t.Context()) {
		got = append(got, sub)
	}
	require.Equal(t, []string{"api-x.scanme.sh", "web-x.scanme.sh", "api-y.scanme.sh", "web-y.scanme.sh"}, got)
}

func TestMinedNamesComeBeforePatternNames(t *testing.T) {
	m, err := New(&Options{
		Mode:        "both",
		Domains:     []string{"api-prod-1.example.com", "api-prod-2.example.com", "api-dev-1.example.com"},
		Patterns:    []string{"{{sub}}-zz.{{suffix}}"},
		Payloads:    map[string][]string{"word": {"unused"}},
		MaxSize:     math.MaxInt,
		MinDistance: 1,
		MaxDistance: 3,
	})
	require.NoError(t, err)

	var got []string
	for sub := range m.Execute(t.Context()) {
		got = append(got, sub)
	}
	require.NotEmpty(t, got)
	firstPattern := len(got)
	for i, sub := range got {
		if sub == "api-prod-1-zz.example.com" || sub == "api-prod-2-zz.example.com" || sub == "api-dev-1-zz.example.com" {
			firstPattern = i
			break
		}
	}
	require.Less(t, firstPattern, len(got))
	require.Positive(t, firstPattern, "mined names should come first")
}
