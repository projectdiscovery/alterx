package alterx

import (
	"context"
	_ "embed"
	"strings"
)

//go:embed labels.txt
var defaultLabelsBin string

// DefaultLabels are the labels the most root domains use, most common first.
// They are used with the default patterns.
var DefaultLabels = parseLabels(defaultLabelsBin)

func parseLabels(data string) []string {
	var labels []string
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			labels = append(labels, line)
		}
	}
	return labels
}

// emitLabels yields each learned label under each distinct suffix of the
// inputs. It reports false when ctx ends.
func (m *Mutator) emitLabels(ctx context.Context, results chan<- string) bool {
	return m.walkLabels(func(name string) bool {
		select {
		case <-ctx.Done():
			return false
		case results <- name:
			return true
		}
	})
}

// walkLabels tries the whole list under one suffix before the next, which
// found more names at 10K guesses on the recall benchmark than trying each
// label under every suffix, and as many at 100K.
func (m *Mutator) walkLabels(yield func(string) bool) bool {
	if len(m.labels) == 0 {
		return true
	}
	seen := map[string]bool{}
	for _, v := range m.Inputs {
		if seen[v.Suffix] {
			continue
		}
		seen[v.Suffix] = true
		for _, label := range m.labels {
			if !yield(label + "." + v.Suffix) {
				return false
			}
		}
	}
	return true
}
