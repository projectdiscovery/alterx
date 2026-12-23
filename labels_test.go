package alterx

import (
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLabelsUnderEachSuffix(t *testing.T) {
	saved := DefaultLabels
	DefaultLabels = []string{"www", "api"}
	t.Cleanup(func() { DefaultLabels = saved })

	m, err := New(&Options{Domains: []string{"a.example.com", "b.example.com", "c.eu.example.com"}, MaxSize: math.MaxInt})
	require.NoError(t, err)
	var got []string
	m.walkLabels(func(name string) bool {
		got = append(got, name)
		return true
	})
	require.Equal(t, []string{"www.example.com", "api.example.com", "www.eu.example.com", "api.eu.example.com"}, got)
}

func TestLabelsUnderBusiestSuffixFirst(t *testing.T) {
	saved := DefaultLabels
	DefaultLabels = []string{"www"}
	t.Cleanup(func() { DefaultLabels = saved })

	m, err := New(&Options{Domains: []string{"a.eu.example.com", "b.us.example.com", "c.us.example.com"}, MaxSize: math.MaxInt})
	require.NoError(t, err)
	var got []string
	m.walkLabels(func(name string) bool {
		got = append(got, name)
		return true
	})
	require.Equal(t, []string{"www.us.example.com", "www.eu.example.com"}, got)
}

func TestDefaultLabels(t *testing.T) {
	require.Len(t, DefaultLabels, 3026)
	require.Equal(t, "www", DefaultLabels[0])
	letters := make([]string, 26)
	for i := range letters {
		letters[i] = string(rune('a' + i))
	}
	require.Equal(t, letters, DefaultLabels[3000:], "the single letters follow the learned labels")
	require.NotContains(t, DefaultLabels, "wildcard")
}

func TestWalkLabelsSkipsWhenDisabled(t *testing.T) {
	var domains []string
	for i := 0; i < 1000; i++ {
		domains = append(domains, fmt.Sprintf("h%d.zone%d.example.com", i, i))
	}
	m, err := New(&Options{Domains: domains, MaxSize: math.MaxInt})
	require.NoError(t, err)
	m.labels = nil
	allocs := testing.AllocsPerRun(5, func() {
		m.walkLabels(func(string) bool { return true })
	})
	require.Zero(t, allocs)
}

// Inputs without a registrable domain have no suffix, so labels would come out
// as bare names such as "www.".
func TestNoLabelsWithoutRegistrableDomain(t *testing.T) {
	saved := DefaultLabels
	DefaultLabels = []string{"www", "api"}
	t.Cleanup(func() { DefaultLabels = saved })

	m, err := New(&Options{Domains: []string{"localhost", "co.uk", "a.example.com"}, MaxSize: math.MaxInt})
	require.NoError(t, err)
	var got []string
	m.walkLabels(func(name string) bool {
		got = append(got, name)
		return true
	})
	require.Equal(t, []string{"www.example.com", "api.example.com"}, got)
}
