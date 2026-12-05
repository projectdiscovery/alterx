package alterx

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func sends(names ...string) phase {
	return func(ctx context.Context, results chan<- string) bool {
		for _, name := range names {
			select {
			case <-ctx.Done():
				return false
			case results <- name:
			}
		}
		return true
	}
}

func TestInterleaveTakesPhasesInTurn(t *testing.T) {
	results := make(chan string, 10)
	require.True(t, interleave(context.Background(), results, sends("a1", "a2", "a3"), sends(), sends("b1")))
	close(results)
	var got []string
	for name := range results {
		got = append(got, name)
	}
	require.Equal(t, []string{"a1", "b1", "a2", "a3"}, got)
}

func TestInterleaveStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	results := make(chan string)
	done := make(chan bool)
	go func() { done <- interleave(ctx, results, sends("a1", "a2"), sends("b1")) }()
	require.Equal(t, "a1", <-results)
	cancel()
	require.False(t, <-done)
}

func TestInterleaveCancelDoesNotWaitForSlowPhase(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	results := make(chan string, 1)
	slow := func(ctx context.Context, results chan<- string) bool {
		time.Sleep(2 * time.Second)
		return false
	}
	done := make(chan bool)
	go func() { done <- interleave(ctx, results, sends("a1"), slow) }()
	require.Equal(t, "a1", <-results)
	cancel()
	select {
	case ok := <-done:
		require.False(t, ok)
	case <-time.After(500 * time.Millisecond):
		t.Fatal("interleave kept waiting for a slow phase after cancel")
	}
}
