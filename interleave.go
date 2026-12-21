package alterx

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// phase sends its names to results and reports false when ctx ends.
type phase func(ctx context.Context, results chan<- string) bool

// source is a named phase, so the output can be counted per source. turns is
// how many names it gives each round of interleave; zero means one.
type source struct {
	name  string
	emit  phase
	turns int
}

// candidate is a generated name and the source that produced it.
type candidate struct {
	name, source string
}

// jsonLine is the -jsonl record of c, newline terminated. Root is empty for
// names without a registrable domain.
func (c candidate) jsonLine() []byte {
	root, _ := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(strings.TrimSuffix(c.name, ".")))
	line, _ := json.Marshal(struct {
		Host   string `json:"host"`
		Root   string `json:"root,omitempty"`
		Source string `json:"source"`
	}{c.name, root, c.source})
	return append(line, '\n')
}

// sourceCounts counts output names per source, in the order sources first
// produced one.
type sourceCounts []sourceCount

type sourceCount struct {
	source string
	count  int
}

func (c *sourceCounts) add(source string) {
	for i := range *c {
		if (*c)[i].source == source {
			(*c)[i].count++
			return
		}
	}
	*c = append(*c, sourceCount{source, 1})
}

// String formats the counts as a suffix for the summary log line.
func (c sourceCounts) String() string {
	if len(c) == 0 {
		return ""
	}
	parts := make([]string, len(c))
	for i, sc := range c {
		parts[i] = fmt.Sprintf("%s %d", sc.source, sc.count)
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

// interleave takes source.turns names from each source in turn until all
// are done, so a long source cannot hold back the best names of the next. On
// the recall benchmark this found as many names at 100K guesses as running the
// sources one after another, and more at 10K. It reports false when ctx ends.
func interleave(ctx context.Context, results chan<- candidate, sources ...source) bool {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	chans := make([]chan string, len(sources))
	for i, src := range sources {
		ch := make(chan string)
		chans[i] = ch
		go func() {
			defer close(ch)
			src.emit(ctx, ch)
		}()
	}
	for live := len(chans); live > 0; {
		for i, ch := range chans {
			if ch == nil {
				continue
			}
			for range max(sources[i].turns, 1) {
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
					break
				}
				select {
				case <-ctx.Done():
					return false
				case results <- candidate{name, sources[i].name}:
				}
			}
		}
	}
	return ctx.Err() == nil
}
