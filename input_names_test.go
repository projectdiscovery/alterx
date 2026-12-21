package alterx

import (
	"bytes"
	"context"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInputsAreNeverOutput(t *testing.T) {
	inputs := []string{"api-prod-1.example.com", "api-dev-1.example.com", "Www.Example.com", "https://web-prod-1.example.com", "web-dev-1.example.com:443"}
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
			host, err := inputHost(in)
			require.NoError(t, err)
			require.False(t, got[host], "%s mode output input %s", mode, in)
		}
	}
}

func TestWildcardAndTrailingDotInputsAreNeverOutput(t *testing.T) {
	cases := []struct {
		name string
		opts Options
		skip string
	}{
		{"wildcard", Options{Domains: []string{"*.api.example.com"}, Patterns: []string{"{{sub}}.{{root}}", "www.{{root}}"}}, "api.example.com"},
		{"trailing dot", Options{Domains: []string{"example.com."}, Patterns: []string{"{{root}}.", "new.{{root}}"}}, "example.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.opts.MaxSize = math.MaxInt
			m, err := New(&tc.opts)
			require.NoError(t, err)
			var buff bytes.Buffer
			require.NoError(t, m.ExecuteWithWriter(&buff))
			require.NotEmpty(t, strings.Fields(buff.String()))
			for _, name := range strings.Fields(buff.String()) {
				require.NotEqual(t, tc.skip, strings.TrimSuffix(strings.ToLower(name), "."), "output input %s", name)
			}
		})
	}
}

func TestExcludeStillWorksWithInputs(t *testing.T) {
	m, err := New(&Options{Domains: []string{"example.com"}, Patterns: []string{"a.{{root}}", "b.{{root}}", "{{root}}"}, Exclude: []string{"A.example.com"}, MaxSize: math.MaxInt})
	require.NoError(t, err)
	var buff bytes.Buffer
	require.NoError(t, m.ExecuteWithWriter(&buff))
	require.Equal(t, []string{"b.example.com"}, strings.Fields(buff.String()))
}

// Mined patterns regenerate inputs, and every name a source sends costs one of
// its interleave turns, so emitMined must skip inputs itself.
func TestMinedSkipsInputs(t *testing.T) {
	inputs := []string{"https://api1.example.com", "api2.example.com:443", "API3.example.com", "dev-api.example.com", "stage-web.example.com", "web2.example.com"}
	m, err := New(&Options{Mode: "discover", Domains: inputs, MaxSize: math.MaxInt})
	require.NoError(t, err)
	results := make(chan string)
	go func() {
		defer close(results)
		m.emitMined(context.Background(), results)
	}()
	var mined int
	for name := range results {
		mined++
		require.NotContains(t, name, "://", "mined sent a URL")
		for _, in := range inputs {
			host, err := inputHost(in)
			require.NoError(t, err)
			require.NotEqual(t, host, strings.ToLower(name), "mined sent input %s as %q", in, name)
		}
	}
	require.NotZero(t, mined, "no mined names, so the test proves nothing")
}
