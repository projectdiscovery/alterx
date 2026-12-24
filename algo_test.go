package alterx

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

// A pattern with several payloads must expand in the same order on every run,
// or -limit keeps a different set of names each time.
func TestPermutationOrderIsStable(t *testing.T) {
	want := "www-1.example.com\napi-1.example.com\nwww-2.example.com\n"
	for range 50 {
		m, err := New(&Options{
			Domains:  []string{"mail.example.com"},
			Patterns: []string{"{{word}}-{{number}}.{{suffix}}"},
			Payloads: map[string][]string{"word": {"www", "api"}, "number": {"1", "2"}},
			Limit:    3,
			MaxSize:  1 << 20,
		})
		require.NoError(t, err)

		var got bytes.Buffer
		require.NoError(t, m.ExecuteWithWriter(&got))
		require.Equal(t, want, got.String())
	}
}
