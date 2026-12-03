package patternmining

import (
	"slices"
	"strconv"
	"strings"
)

// editClosures returns, for each item in order, the items closer than delta to
// it, skipping closures already returned.
func (m *Miner) editClosures(items []string, delta int) [][]string {
	in := make(map[int32]bool, len(items))
	for _, item := range items {
		in[int32(m.index[item])] = true
	}
	var ret [][]string
	seen := map[string]bool{}
	var key strings.Builder
	for _, a := range items {
		ia := int32(m.index[a])
		members := []int32{ia}
		for _, nb := range m.near[ia] {
			if int(nb.dist) < delta && in[nb.host] {
				members = append(members, nb.host)
			}
		}
		slices.Sort(members)
		key.Reset()
		for _, i := range members {
			key.WriteString(strconv.Itoa(int(i)))
			key.WriteByte(',')
		}
		if seen[key.String()] {
			continue
		}
		seen[key.String()] = true
		closure := make([]string, len(members))
		for i, idx := range members {
			closure[i] = m.hosts[idx]
		}
		ret = append(ret, closure)
	}
	return ret
}
