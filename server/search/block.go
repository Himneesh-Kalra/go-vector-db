package search

import (
	"math"
	"runtime"
	"sort"
	"sync"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

const (
	chunkSlots = 4096 // vectors in one chunk of a block
	// minPerWorker is the fewest vectors worth giving a core of their own.
	minPerWorker = 4096
)

// vectorBlock holds one table's vectors, scaled to length 1 so that cosine
// similarity is a dot product. They lie side by side in fixed-size chunks, and a
// vector's slot never moves.
type vectorBlock struct {
	dim    int
	chunks [][]float32
	ids    []string // by slot
	dead   []bool   // by slot
	free   []int    // dead slots that a later insert may use
	slots  map[string]int

	// keepDead leaves the values of dead slots in place, for a graph that still
	// leads through them. An update then moves the vector to another slot.
	keepDead bool
}

func newVectorBlock(dim int) *vectorBlock {
	return &vectorBlock{dim: dim, slots: make(map[string]int)}
}

// loadBlock returns a block with the vectors of the most common size, or nil if
// there are none.
func loadBlock(vectors map[string]models.Vector) *vectorBlock {
	dim := models.DominantDim(vectors, "")
	if dim == 0 {
		return nil
	}
	b := newVectorBlock(dim)
	for id, vec := range vectors {
		if len(vec.Values) == dim {
			b.set(id, vec.Values)
		}
	}
	return b
}

// results turns hits into search results with the values stored in table.
func (b *vectorBlock) results(hits []hit, table map[string]models.Vector) []Result {
	out := make([]Result, len(hits))
	for i, h := range hits {
		id := b.ids[h.slot]
		out[i] = Result{ID: id, Score: h.score, Values: table[id].Values}
	}
	return out
}

func (b *vectorBlock) row(slot int) []float32 {
	start := (slot % chunkSlots) * b.dim
	return b.chunks[slot/chunkSlots][start : start+b.dim]
}

// set stores values, which must have the block's size, under id and returns their slot.
func (b *vectorBlock) set(id string, values []float32) int {
	if b.keepDead {
		b.remove(id)
	}
	slot, ok := b.slots[id]
	switch {
	case ok:
	case len(b.free) > 0:
		slot = b.free[len(b.free)-1]
		b.free = b.free[:len(b.free)-1]
		b.ids[slot], b.dead[slot] = id, false
	default:
		slot = len(b.ids)
		if slot%chunkSlots == 0 {
			b.chunks = append(b.chunks, make([]float32, chunkSlots*b.dim))
		}
		b.ids = append(b.ids, id)
		b.dead = append(b.dead, false)
	}
	b.slots[id] = slot
	unitInto(b.row(slot), values)
	return slot
}

func (b *vectorBlock) remove(id string) {
	slot, ok := b.slots[id]
	if !ok {
		return
	}
	delete(b.slots, id)
	b.ids[slot], b.dead[slot] = "", true
	if !b.keepDead {
		b.free = append(b.free, slot)
	}
}

// search returns the k live slots most similar to query, best first. query must
// have the block's size and length 1.
func (b *vectorBlock) search(query []float32, k int) []hit {
	return bestOf(len(b.ids), min(k, len(b.slots)), func(best *topK, from, to int) {
		for slot := from; slot < to; slot++ {
			if !b.dead[slot] {
				best.offer(slot, dot(query, b.row(slot)))
			}
		}
	})
}

// searchAmong is search among the vectors with the given IDs, which must differ.
func (b *vectorBlock) searchAmong(query []float32, k int, ids []string) []hit {
	return bestOf(len(ids), min(k, len(ids)), func(best *topK, from, to int) {
		for _, id := range ids[from:to] {
			if slot, ok := b.slots[id]; ok {
				best.offer(slot, dot(query, b.row(slot)))
			}
		}
	})
}

// bestOf splits the range from 0 to n between the processors, calls scan for each
// part, and returns the k best of the hits it offers, best first.
func bestOf(n, k int, scan func(best *topK, from, to int)) []hit {
	if k <= 0 {
		return nil
	}
	workers := max(1, min(runtime.GOMAXPROCS(0), n/minPerWorker))
	parts := make([]topK, workers)
	run := func(w int) {
		part := topK{k: k, hits: make([]hit, 0, min(k, n/workers+1))}
		scan(&part, w*n/workers, (w+1)*n/workers)
		parts[w] = part
	}
	var wg sync.WaitGroup
	for w := 1; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			run(w)
		}()
	}
	run(0)
	wg.Wait()

	var hits []hit
	for _, part := range parts {
		hits = append(hits, part.hits...)
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	return hits[:min(k, len(hits))]
}

// unitInto writes v scaled to length 1 into dst. A zero vector stays zero.
func unitInto(dst, v []float32) {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	scale := 0.0
	if sum > 0 {
		scale = 1 / math.Sqrt(sum)
	}
	for i, x := range v {
		dst[i] = float32(float64(x) * scale)
	}
}

// dot is the dot product of two vectors of the same size, unrolled so that the
// processor can work on several elements at once.
func dot(a, b []float32) float32 {
	b = b[:len(a)]
	var s0, s1, s2, s3 float32
	i := 0
	for ; i+4 <= len(a); i += 4 {
		s0 += a[i] * b[i]
		s1 += a[i+1] * b[i+1]
		s2 += a[i+2] * b[i+2]
		s3 += a[i+3] * b[i+3]
	}
	for ; i < len(a); i++ {
		s0 += a[i] * b[i]
	}
	return s0 + s1 + s2 + s3
}

// freeDead lets later inserts use the dead slots, except those linked in g.
func (b *vectorBlock) freeDead(g *graph) {
	b.free = b.free[:0]
	for slot, dead := range b.dead {
		if dead && (g == nil || slot >= len(g.nodes) || !g.nodes[slot].linked) {
			b.free = append(b.free, slot)
		}
	}
}
