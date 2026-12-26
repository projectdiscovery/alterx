package alterx

import (
	"context"
	"maps"
	"slices"
)

// ClusterBombCallback is invoked for each permutation; return false to abort generation.
type ClusterBombCallback func(varMap map[string]interface{}) bool

// Nth Order ClusterBomb with variable length array/values
func ClusterBomb(ctx context.Context, payloads *IndexMap, callback ClusterBombCallback, Vector []string) {
	// The Goal of implementation is to reduce number of arbitary values by constructing a vector

	// Algorithm
	// step 1) Initialize/Input a IndexMap(Here: payloads)
	// indexMap is nothing but a map with all of keys indexed in a different map

	// step 2) Vector is n length array such that n = len(payloads)
	// Each value in payloads(IndexMap) contains a array
	// ex: payloads["word"] = []string{"api","dev","cloud"}

	// step 3) Initial length of Vector is 0 . By using recursion
	// we construct a Vector with all possible values of payloads[N] where N = 0 < len(payloads)

	// step 4) At end of recursion len(Vector) == len(payloads).Cap() - 1
	// which translates that Vn = {r0,r1,...,rn} and only rn is missing
	// in this case/situation iterate over all possible values of rn i.e payload.GetNth(n)
	if ctx.Err() != nil {
		return
	}

	if len(Vector) == payloads.Cap()-1 {
		// end of vector
		vectorMap := map[string]interface{}{}
		for k, v := range Vector {
			// construct a map[variable]=value with all available vectors
			vectorMap[payloads.KeyAtNth(k)] = v
		}
		// one element a.k.a last element is missing from ^ map
		index := len(Vector)
		for _, elem := range payloads.GetNth(index) {
			select {
			case <-ctx.Done():
				return
			default:
			}
			vectorMap[payloads.KeyAtNth(index)] = elem
			if !callback(vectorMap) {
				return
			}
		}
		return
	}

	// step 5) if vector is not filled until payload.Cap()-1
	// iterate over rth variable payloads and execute them using recursion
	// if Vector is empty or at 1st index fix iterate over xth position
	index := len(Vector)
	for _, v := range payloads.GetNth(index) {
		select {
		case <-ctx.Done():
			return
		default:
		}
		var tmp []string
		if len(Vector) > 0 {
			tmp = append(tmp, Vector...)
		}
		tmp = append(tmp, v)
		ClusterBomb(ctx, payloads, callback, tmp) // Recursion
	}
}

type IndexMap struct {
	values  map[string][]string
	indexes map[int]string
}

func (o *IndexMap) GetNth(n int) []string {
	return o.values[o.indexes[n]]
}

func (o *IndexMap) Cap() int {
	return len(o.values)
}

// KeyAtNth returns key present at Nth position
func (o *IndexMap) KeyAtNth(n int) string {
	return o.indexes[n]
}

// NewIndexMap returns type such that elements of map can be retrieved by a fixed index.
// Keys are indexed in sorted order, so equal maps always give the same permutation order.
func NewIndexMap(values map[string][]string) *IndexMap {
	i := &IndexMap{
		values: values,
	}
	indexes := make(map[int]string, len(values))
	for n, k := range slices.Sorted(maps.Keys(values)) {
		indexes[n] = k
	}
	i.indexes = indexes
	return i
}
