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
