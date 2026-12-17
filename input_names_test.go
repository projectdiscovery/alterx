package alterx

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInputsAreNeverOutput(t *testing.T) {
	inputs := []string{"api-prod-1.example.com", "api-dev-1.example.com", "Www.Example.com"}
	for _, mode := range []string{"default", "both"} {
		m, err := New(&Options{Mode: mode, Domains: inputs, MaxSize: math.MaxInt})
		require.NoError(t, err)
		var buff bytes.Buffer
		require.NoError(t, m.ExecuteWithWriter(&buff))
		got := map[string]bool{}
		for _, name := range strings.Fields(buff.String()) {
			got[strings.ToLower(name)] = true
		}
		for _, in := range inputs {
			require.False(t, got[strings.ToLower(in)], "%s mode output input %s", mode, in)
		}
	}
}
