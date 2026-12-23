package alterx

import (
	"context"
	_ "embed"
	"sort"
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
// label under every suffix, and as many at 100K. Suffixes shared by more
// inputs go first, which raised holdout recall at 10K from 0.529 to 0.5448.
func (m *Mutator) walkLabels(yield func(string) bool) bool {
	if len(m.labels) == 0 {
		return true
	}
	count := map[string]int{}
	var suffixes []string
	for _, v := range m.Inputs {
		// inputs without a registrable domain, such as localhost, have none
		if v.Suffix == "" {
			continue
		}
		if count[v.Suffix] == 0 {
			suffixes = append(suffixes, v.Suffix)
		}
		count[v.Suffix]++
	}
	sort.SliceStable(suffixes, func(a, b int) bool { return count[suffixes[a]] > count[suffixes[b]] })
	for _, suffix := range suffixes {
		for _, label := range m.labels {
			if !yield(label + "." + suffix) {
				return false
			}
		}
	}
	return true
}
