package alterx

import (
	"bytes"
	"cmp"
	"context"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

var testConfig = Config{
	Patterns: []string{
		"{{sub}}-{{word}}.{{root}}", // ex: api-prod.scanme.sh
		"{{word}}-{{sub}}.{{root}}", // ex: prod-api.scanme.sh
		"{{word}}.{{sub}}.{{root}}", // ex: prod.api.scanme.sh
		"{{sub}}.{{word}}.{{root}}", // ex: api.prod.scanme.sh
	},
	Payloads: map[string][]string{
		"word": {"dev", "lib", "prod", "stage", "wp"},
	},
}

func TestMutatorCount(t *testing.T) {
	opts := &Options{
		Domains: []string{"api.scanme.sh", "chaos.scanme.sh", "nuclei.scanme.sh", "cloud.nuclei.scanme.sh"},
	}
	opts.Patterns = testConfig.Patterns
	opts.Payloads = testConfig.Payloads

	expectedCount := len(opts.Patterns) * len(opts.Payloads["word"]) * len(opts.Domains)
	m, err := New(opts)
	require.Nil(t, err)
	require.EqualValues(t, expectedCount, m.EstimateCount())
}

func TestMutatorResults(t *testing.T) {
	opts := &Options{
		Domains: []string{"api.scanme.sh", "chaos.scanme.sh", "nuclei.scanme.sh", "cloud.nuclei.scanme.sh"},
	}
	opts.Patterns = testConfig.Patterns
	opts.Payloads = testConfig.Payloads
	opts.MaxSize = math.MaxInt
	m, err := New(opts)
	require.Nil(t, err)
	var buff bytes.Buffer
	err = m.ExecuteWithWriter(&buff)
	require.Nil(t, err)
	count := strings.Split(strings.TrimSpace(buff.String()), "\n")
	require.EqualValues(t, 80, len(count), buff.String())
}

func TestExecuteDiscoverHonorsCancelledContext(t *testing.T) {
	previous := DedupeResults
	DedupeResults = false
	t.Cleanup(func() {
		DedupeResults = previous
	})

	m, err := New(&Options{
		Mode: "discover",
		Domains: []string{
			"api-prod-1.example.com",
			"api-prod-2.example.com",
			"api-prod-3.example.com",
		},
		MaxSize:     math.MaxInt,
		MinDistance: 1,
		MaxDistance: 3,
	})
	require.NoError(t, err)

	require.Len(t, m.miners, 1)
	mined, err := m.miners[0].miner.Mine()
	require.NoError(t, err)
	require.NotEmpty(t, m.miners[0].miner.GenerateFromPatterns(mined.Patterns))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var got []string
	for sub := range m.Execute(ctx) {
		got = append(got, sub)
	}
	require.Empty(t, got)
}

func TestMutatorLineLimit(t *testing.T) {
	opts := &Options{
		Domains: []string{"api.scanme.sh", "chaos.scanme.sh", "nuclei.scanme.sh", "cloud.nuclei.scanme.sh"},
		Limit:   5,
	}
	opts.Patterns = testConfig.Patterns
	opts.Payloads = testConfig.Payloads
	opts.MaxSize = math.MaxInt
	m, err := New(opts)
	require.Nil(t, err)
	var buff bytes.Buffer
	err = m.ExecuteWithWriter(&buff)
	require.Nil(t, err)
	lines := strings.Split(strings.TrimSpace(buff.String()), "\n")
	require.EqualValues(t, 5, len(lines))
	require.EqualValues(t, 5, m.payloadCount)
}

func TestEnrichPayloadsMultiLevelInputs(t *testing.T) {
	opts := &Options{
		Domains:  []string{"cloud.nuclei.scanme.sh", "api.scanme.sh"},
		Patterns: testConfig.Patterns,
		Payloads: map[string][]string{"word": {"dev"}},
		Enrich:   true,
	}
	m, err := New(opts)
	require.Nil(t, err)

	words := m.Options.Payloads["word"]
	require.Contains(t, words, "nuclei")
	require.Contains(t, words, "api")
	require.NotContains(t, words, "nucleiapi")
}

// setDefaultConfig replaces DefaultConfig for the duration of the test.
// Tests that use it must not call t.Parallel.
func setDefaultConfig(t *testing.T, cfg Config) {
	t.Helper()

	saved, savedSiblings, savedLabels := DefaultConfig, DefaultSiblings, DefaultLabels
	DefaultConfig, DefaultSiblings, DefaultLabels = cfg, nil, nil

	t.Cleanup(func() { DefaultConfig, DefaultSiblings, DefaultLabels = saved, savedSiblings, savedLabels })
}

func TestEnrichDoesNotLeakAcrossNewCalls(t *testing.T) {
	setDefaultConfig(t, Config{
		Patterns: []string{"{{sub}}-{{word}}.{{suffix}}"},
		Payloads: map[string][]string{"word": {"dev"}},
	})

	_, err := New(&Options{Domains: []string{"secretproject.target-a.com"}, Enrich: true})
	require.NoError(t, err)

	m, err := New(&Options{Domains: []string{"api.target-b.com"}})
	require.NoError(t, err)

	var got []string
	for sub := range m.Execute(context.Background()) {
		got = append(got, sub)
	}

	require.Equal(t, []string{"api-dev.target-b.com"}, got)
}

func TestEnrichDoesNotLeakAcrossReusedOptions(t *testing.T) {
	setDefaultConfig(t, Config{
		Patterns: []string{"{{sub}}-{{word}}.{{suffix}}"},
		Payloads: map[string][]string{"word": {"dev"}},
	})

	opts := &Options{Enrich: true}

	opts.Domains = []string{"secretproject.target-a.com"}
	_, err := New(opts)
	require.NoError(t, err)

	opts.Domains = []string{"api.target-b.com"}
	m, err := New(opts)
	require.NoError(t, err)

	var got []string
	for sub := range m.Execute(context.Background()) {
		got = append(got, sub)
	}

	require.Equal(t, []string{"api-dev.target-b.com"}, got)
}

func TestNewDoesNotModifyOptions(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"", "default", "discover", "both"} {
		t.Run(cmp.Or(mode, "unset"), func(t *testing.T) {
			t.Parallel()

			newOptions := func() *Options {
				return &Options{
					Domains: []string{"api-1.example.com", "api-2.example.com"},
					Enrich:  true,
					Mode:    mode,
				}
			}
			opts := newOptions()

			_, err := New(opts)
			require.NoError(t, err)
			require.Equal(t, newOptions(), opts)
		})
	}
}

func TestNewTrailingDotDomains(t *testing.T) {
	for _, mode := range []string{"default", "discover", "both"} {
		t.Run(mode, func(t *testing.T) {
			domains := []string{"api-1.example.com.", "api-2.example.com."}
			m, err := New(&Options{Domains: domains, Mode: mode})
			require.NoError(t, err)
			require.Equal(t, []string{"api-1.example.com", "api-2.example.com"}, m.Options.Domains)
			require.Equal(t, []string{"api-1.example.com.", "api-2.example.com."}, domains)
			if mode != "default" {
				require.Len(t, m.miners, 1)
				require.Equal(t, "example.com", m.miners[0].root)
			}
		})
	}
}

func TestNewDoesNotModifyCallerPayloads(t *testing.T) {
	payloads := map[string][]string{"word": {"dev", "dev"}}
	_, err := New(&Options{
		Domains:  []string{"secretproject.target-a.com"},
		Patterns: testConfig.Patterns,
		Payloads: payloads,
		Enrich:   true,
	})
	require.NoError(t, err)
	require.Equal(t, map[string][]string{"word": {"dev", "dev"}}, payloads)
}

func TestNewConcurrentEnrich(t *testing.T) {
	setDefaultConfig(t, Config{
		Patterns: []string{"{{sub}}-{{word}}.{{suffix}}"},
		Payloads: map[string][]string{"word": {"dev"}},
	})

	subs := []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel"}
	mutators := make([]*Mutator, len(subs))
	errs := make([]error, len(subs))

	var wg sync.WaitGroup
	for i, sub := range subs {
		wg.Go(func() {
			mutators[i], errs[i] = New(&Options{Domains: []string{sub + ".example.com"}, Enrich: true})
		})
	}

	wg.Wait()

	for i, sub := range subs {
		require.NoError(t, errs[i])
		require.ElementsMatch(t, []string{sub, "dev"}, mutators[i].Options.Payloads["word"], sub)
	}
}

func Test_Mutator_unknownPlaceholder(t *testing.T) {
	tests := []struct {
		name     string
		domains  []string
		patterns []string
		wantErr  string
	}{
		{
			name:     "unknown placeholder is rejected",
			domains:  []string{"api.example.com"},
			patterns: []string{"{{bogus}}.{{suffix}}"},
			wantErr:  "unknown placeholder {{bogus}}",
		},
		{
			name:     "unknown placeholder with underscore is rejected",
			domains:  []string{"api.example.com"},
			patterns: []string{"{{bogus_name}}.{{suffix}}"},
			wantErr:  "unknown placeholder {{bogus_name}}",
		},
		{
			name:     "unknown placeholder with dash is rejected",
			domains:  []string{"api.example.com"},
			patterns: []string{"{{bogus-name}}.{{suffix}}"},
			wantErr:  "unknown placeholder {{bogus-name}}",
		},
		{
			name:     "documented but unsatisfied placeholder is still allowed",
			domains:  []string{"api.example.com"},
			patterns: []string{"{{sub1}}-{{suffix}}"},
		},
		{
			name:     "input variable",
			domains:  []string{"api.example.com"},
			patterns: []string{"{{sub}}-{{suffix}}"},
		},
		{
			name:     "payload key",
			domains:  []string{"api.example.com"},
			patterns: []string{"{{word}}.{{root}}"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(&Options{
				Domains:  tt.domains,
				Patterns: tt.patterns,
				MaxSize:  math.MaxInt,
			})
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestExcludeSkipsNamesBeforeLimit(t *testing.T) {
	exclude := []string{"api-dev.scanme.sh", "API-LIB.scanme.sh", "api-prod.scanme.sh"}
	m, err := New(&Options{
		Domains:  []string{"api.scanme.sh"},
		Patterns: []string{"{{sub}}-{{word}}.{{root}}"},
		Payloads: testConfig.Payloads,
		Exclude:  exclude,
		Limit:    2,
		MaxSize:  math.MaxInt,
	})
	require.NoError(t, err)
	var buff bytes.Buffer
	require.NoError(t, m.ExecuteWithWriter(&buff))
	require.ElementsMatch(t, []string{"api-stage.scanme.sh", "api-wp.scanme.sh"}, strings.Fields(buff.String()))
}

func TestExcludeIgnoresCase(t *testing.T) {
	m, err := New(&Options{
		Domains:  []string{"api.scanme.sh"},
		Patterns: []string{"API-{{word}}.{{root}}"},
		Payloads: map[string][]string{"word": {"dev", "prod"}},
		Exclude:  []string{"api-dev.scanme.sh"},
		MaxSize:  math.MaxInt,
	})
	require.NoError(t, err)
	var buff bytes.Buffer
	require.NoError(t, m.ExecuteWithWriter(&buff))
	require.Equal(t, []string{"API-prod.scanme.sh"}, strings.Fields(buff.String()))
}

func TestExcludeIgnoresTrailingDot(t *testing.T) {
	m, err := New(&Options{
		Domains:  []string{"api.scanme.sh"},
		Patterns: []string{"{{sub}}-{{word}}.{{root}}"},
		Payloads: map[string][]string{"word": {"dev", "prod"}},
		Exclude:  []string{"API-DEV.scanme.sh."},
		MaxSize:  math.MaxInt,
	})
	require.NoError(t, err)
	var buff bytes.Buffer
	require.NoError(t, m.ExecuteWithWriter(&buff))
	require.Equal(t, []string{"api-prod.scanme.sh"}, strings.Fields(buff.String()))
}
