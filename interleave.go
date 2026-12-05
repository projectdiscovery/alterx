package alterx

import "context"

// phase sends its names to results and reports false when ctx ends.
type phase func(ctx context.Context, results chan<- string) bool

// interleave takes one name from each phase in turn until all are done, so a
// long phase cannot hold back the best names of the next. On the recall
// benchmark this found as many names at 100K guesses as running the phases one
// after another, and more at 10K. It reports false when ctx ends.
func interleave(ctx context.Context, results chan<- string, phases ...phase) bool {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	chans := make([]chan string, len(phases))
	for i, run := range phases {
		ch := make(chan string)
		chans[i] = ch
		go func() {
			defer close(ch)
			run(ctx, ch)
		}()
	}
	for live := len(chans); live > 0; {
		for i, ch := range chans {
			if ch == nil {
				continue
			}
			var name string
			var ok bool
			select {
			case <-ctx.Done():
				return false
			case name, ok = <-ch:
			}
			if !ok {
				chans[i] = nil
				live--
				continue
			}
			select {
			case <-ctx.Done():
				return false
			case results <- name:
			}
		}
	}
	return ctx.Err() == nil
}
