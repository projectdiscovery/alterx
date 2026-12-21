package alterx

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func sends(names ...string) source {
	return source{"test", func(ctx context.Context, results chan<- string) bool {
		for _, name := range names {
			select {
			case <-ctx.Done():
				return false
			case results <- name:
			}
		}
		return true
	}, 1, 0}
}

func TestInterleaveTakesPhasesInTurn(t *testing.T) {
	results := make(chan candidate, 10)
	require.True(t, interleave(context.Background(), results, nil, sends("a1", "a2", "a3"), sends(), sends("b1")))
	close(results)
	var got []string
	for c := range results {
		got = append(got, c.name)
	}
	require.Equal(t, []string{"a1", "b1", "a2", "a3"}, got)
}

func TestInterleaveGivesEachSourceItsTurns(t *testing.T) {
	results := make(chan candidate, 10)
	twice := sends("b1", "b2", "b3")
	twice.turns = 2
	require.True(t, interleave(context.Background(), results, nil, sends("a1", "a2"), twice))
	close(results)
	var got []string
	for c := range results {
		got = append(got, c.name)
	}
	require.Equal(t, []string{"a1", "b1", "b2", "a2", "b3"}, got)
}

func TestInterleaveStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	results := make(chan candidate)
	done := make(chan bool)
	go func() { done <- interleave(ctx, results, nil, sends("a1", "a2"), sends("b1")) }()
	require.Equal(t, "a1", (<-results).name)
	cancel()
	require.False(t, <-done)
}

func TestInterleaveCancelDoesNotWaitForSlowPhase(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	results := make(chan candidate, 1)
	slow := source{"slow", func(ctx context.Context, results chan<- string) bool {
		time.Sleep(2 * time.Second)
		return false
	}, 1, 0}
	done := make(chan bool)
	go func() { done <- interleave(ctx, results, nil, sends("a1"), slow) }()
	require.Equal(t, "a1", (<-results).name)
	cancel()
	select {
	case ok := <-done:
		require.False(t, ok)
	case <-time.After(500 * time.Millisecond):
		t.Fatal("interleave kept waiting for a slow phase after cancel")
	}
}

func TestOutputIsCountedPerSource(t *testing.T) {
	m, err := New(&Options{
		Domains:  []string{"api.scanme.sh", "dev.scanme.sh"},
		Patterns: []string{"{{word}}-{{sub}}.{{suffix}}"},
		Payloads: map[string][]string{"word": {"stage"}},
	})
	require.NoError(t, err)
	m.labels = []string{"admin"}
	var counts sourceCounts
	for c := range m.generate(t.Context()) {
		counts.add(c.source)
	}
	require.Equal(t, " (labels 1, patterns 2)", counts.String())
}

func TestInterleaveStartsLateSourceAfterOthersSent(t *testing.T) {
	late := sends("c1")
	late.after = 2
	results := make(chan candidate, 10)
	require.True(t, interleave(context.Background(), results, nil, sends("a1", "a2", "a3"), late))
	close(results)
	var got []string
	for c := range results {
		got = append(got, c.name)
	}
	require.Equal(t, []string{"a1", "a2", "c1", "a3"}, got)
}

func TestInterleaveStartsLateSourceWhenOthersEnd(t *testing.T) {
	late := sends("c1")
	late.after = 10
	results := make(chan candidate, 10)
	require.True(t, interleave(context.Background(), results, nil, sends("a1"), late))
	close(results)
	var got []string
	for c := range results {
		got = append(got, c.name)
	}
	require.Equal(t, []string{"a1", "c1"}, got)
}

func TestInterleaveLateSourceCountsKeptNames(t *testing.T) {
	late := sends("c1")
	late.after = 2
	keep := func(name string) bool { return name != "a1" }
	results := make(chan candidate, 10)
	require.True(t, interleave(context.Background(), results, keep, sends("a1", "a2", "a3", "a4"), late))
	close(results)
	var got []string
	for c := range results {
		got = append(got, c.name)
	}
	require.Equal(t, []string{"a2", "a3", "c1", "a4"}, got)
}
