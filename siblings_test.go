package alterx

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStepNumber(t *testing.T) {
	for _, tc := range []struct {
		part  string
		delta int
		want  string
		ok    bool
	}{
		{"web02", 1, "web03", true},
		{"web09", 1, "web10", true},
		{"v1", -1, "v0", true},
		{"v1", -2, "", false},
		{"api", 1, "", false},
	} {
		got, ok := stepNumber(tc.part, tc.delta)
		require.Equal(t, tc.ok, ok, tc.part)
		require.Equal(t, tc.want, got, tc.part)
	}
}

func TestSiblingsBestFirstAcrossInputs(t *testing.T) {
	saved := DefaultSiblings
	DefaultSiblings = map[string][]string{"dev": {"prod", "qa"}, "us": {"eu"}}
	t.Cleanup(func() { DefaultSiblings = saved })

	m, err := New(&Options{Domains: []string{"api-dev.example.com", "us.web1.example.com"}, MaxSize: math.MaxInt})
	require.NoError(t, err)
	var got []string
	m.walkSiblings(func(name string) bool {
		got = append(got, name)
		return true
	})
	require.Equal(t, []string{
		"web1.example.com",
		"www.api-dev.example.com", "www.us.web1.example.com",
		"api-prod.example.com", "eu.web1.example.com",
		"api-qa.example.com",
		"us.web2.example.com", "us.web0.example.com", "us.web3.example.com", "us.web4.example.com",
		"api-api.example.com", "api.web1.example.com", "us.api.example.com",
		"dev-dev.example.com", "dev.web1.example.com", "us.dev.example.com",
		"us-dev.example.com", "api-us.example.com", "us.us.example.com",
		"web1-dev.example.com", "api-web1.example.com", "web1.web1.example.com",
	}, got)
	require.EqualValues(t, len(got), m.EstimateCount()-countPatternNames(t, m))
}

func TestOwnPartSwaps(t *testing.T) {
	saved := DefaultSiblings
	DefaultSiblings = map[string][]string{}
	t.Cleanup(func() { DefaultSiblings = saved })

	m, err := New(&Options{Domains: []string{"api-dev.example.com", "api-prod.example.com", "web.example.org"}, MaxSize: math.MaxInt})
	require.NoError(t, err)
	var got []string
	m.walkSiblings(func(name string) bool {
		got = append(got, name)
		return true
	})
	// After the www names and the other roots' names, example.com ranks api (2 names) before
	// dev and prod; example.org has only web, which is already every part of
	// its one name.
	require.Equal(t, []string{
		"www.api-dev.example.com", "www.api-prod.example.com", "www.web.example.org",
		"web.example.com", "api-dev.example.org", "api-prod.example.org",
		"api-api.example.com", "api-api.example.com",
		"dev-dev.example.com", "dev-prod.example.com", "api-dev.example.com",
		"prod-dev.example.com", "api-prod.example.com", "prod-prod.example.com",
	}, got)
}

func TestOtherRoots(t *testing.T) {
	m, err := New(&Options{Domains: []string{"api.example.com", "a.b.example.com", "example.com", "api.example.net", "www.example.net"}, MaxSize: math.MaxInt})
	require.NoError(t, err)
	var got []string
	m.walkOtherRoots(func(name string) bool {
		got = append(got, name)
		return true
	})
	require.Equal(t, []string{"www.example.com", "a.b.example.net"}, got)
}

func TestOtherRootsAreBounded(t *testing.T) {
	var domains []string
	for i := range 2 * maxOtherRootPrefixes {
		domains = append(domains, fmt.Sprintf("p%d.example.com", i))
	}
	domains = append(domains, "www.example.net", "www.example.org")
	m, err := New(&Options{Domains: domains, MaxSize: math.MaxInt})
	require.NoError(t, err)
	count := map[string]int{}
	m.walkOtherRoots(func(name string) bool {
		count[name[strings.Index(name, ".")+1:]]++
		return true
	})
	// www is shared by two roots, so it ranks first and takes one of the slots.
	require.Equal(t, maxOtherRootPrefixes-1, count["example.net"])
	require.Equal(t, maxOtherRootPrefixes-1, count["example.org"])
	require.Equal(t, 1, count["example.com"])
}

func TestParents(t *testing.T) {
	m, err := New(&Options{Domains: []string{"a.b-c.d.example.co.uk"}, MaxSize: math.MaxInt})
	require.NoError(t, err)
	require.Equal(t, []string{"b-c.d.example.co.uk", "d.example.co.uk"}, newLabelParts(m.Inputs[0]).parents())
}

func TestWWWNamesFollowParents(t *testing.T) {
	saved := DefaultSiblings
	DefaultSiblings = map[string][]string{}
	t.Cleanup(func() { DefaultSiblings = saved })

	m, err := New(&Options{Domains: []string{"a.b.example.com", "www.c.example.com", "www-d.example.com", "example.com"}, MaxSize: math.MaxInt})
	require.NoError(t, err)
	var got []string
	m.walkSiblings(func(name string) bool {
		got = append(got, name)
		return true
	})
	require.Equal(t, []string{"b.example.com", "c.example.com", "www.a.b.example.com", "www.www-d.example.com", "www.example.com"}, got[:5])
}

func TestNoWWWNameWithoutRegistrableDomain(t *testing.T) {
	m, err := New(&Options{Domains: []string{"localhost", "co.uk"}, MaxSize: math.MaxInt})
	require.NoError(t, err)
	m.walkSiblings(func(name string) bool {
		require.False(t, strings.HasPrefix(name, "www."), name)
		return true
	})
}

func TestCustomPatternsEmitNoSiblings(t *testing.T) {
	m, err := New(&Options{
		Domains:  []string{"api-dev.example.com"},
		Patterns: []string{"{{word}}.{{suffix}}"},
		Payloads: map[string][]string{"word": {"www"}},
		MaxSize:  math.MaxInt,
	})
	require.NoError(t, err)
	var got []string
	for name := range m.Execute(context.Background()) {
		got = append(got, name)
	}
	require.Equal(t, []string{"www.example.com"}, got)
}

func countPatternNames(t *testing.T, m *Mutator) int {
	t.Helper()
	saved := m.siblings
	m.siblings = nil
	defer func() { m.siblings = saved }()
	return m.EstimateCount()
}
