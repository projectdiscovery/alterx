package alterx

import (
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

func TestDefaultLabels(t *testing.T) {
	require.Len(t, DefaultLabels, 2000)
	require.Equal(t, "www", DefaultLabels[0])
	require.NotContains(t, DefaultLabels, "wildcard")
}
