package alterx

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWalkSiblingsSkipsEmptyParts(t *testing.T) {
	for _, domains := range [][]string{
		{"example.com", "api.example.com", "a.b.example.com"},
		{"localhost", "co.uk", "api.example.com", "a.b.example.com"},
	} {
		m, err := New(&Options{Domains: domains, MaxSize: math.MaxInt})
		require.NoError(t, err)

		var bad []string
		m.walkSiblings(func(name string) bool {
			if strings.HasPrefix(name, ".") || strings.Contains(name, "..") || strings.HasSuffix(name, ".") {
				bad = append(bad, name)
			}
			return true
		})
		require.Empty(t, bad, "domains=%v", domains)
	}
}

func TestWalkSiblingsKeepsBareRootForOwnParts(t *testing.T) {
	m, err := New(&Options{
		Domains: []string{"example.com", "foo-bar.example.com"},
		MaxSize: math.MaxInt,
	})
	require.NoError(t, err)

	var got []string
	m.walkSiblings(func(name string) bool {
		got = append(got, name)
		return true
	})
	require.Contains(t, got, "foo.example.com")
	require.Contains(t, got, "bar.example.com")
	for _, name := range got {
		require.False(t, strings.HasPrefix(name, ".") || strings.Contains(name, "..") || strings.HasSuffix(name, "."), "invalid candidate %q", name)
	}
}
