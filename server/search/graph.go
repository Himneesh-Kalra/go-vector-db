package search

import (
	"math"
	"math/rand"
	"slices"
	"sort"
	"sync"
)

// graph is an HNSW graph (Malkov and Yashunin, 2016) over the slots of a vector
// block. Its nodes lie in layers: all of them in layer 0, ever fewer above.
//
// A new slot first waits. The builder takes waiting slots, plans their links and
// applies the plans. Identical vectors share one node: linked to each other, they
// would form a clump that leads nowhere else. The graph's owner makes sure that plan and search run only while
// nothing changes the graph or the block.
type graph struct {
	block *vectorBlock
	m     int // links a new node gets per layer; layer 0 holds up to twice as many
	ef    int // shortlist size while inserting

	nodes  []graphNode // by slot
	entry  int         // the node where every search starts, in the top layer; -1 if none
	linked int         // nodes in the graph, dead ones included
	dead   int         // dead nodes in the graph
	zero   int         // the node of the zero vectors; -1 if none

	waiting map[int]struct{} // live slots that are not linked yet
	queue   []int            // slots in the order to link them; some no longer wait

	rng     *rand.Rand
	visited sync.Pool // *visitedSet
}

type graphNode struct {
	linked bool
	twin   bool    // reached through another node, which has the same vector
	twins  []int32 // the slots reached through this one, or for a twin that other node
	level  int
	links  [][]int32 // by layer, from 0 to level
	inward int32     // how many layer 0 links lead here
}

func newGraph(block *vectorBlock, m, ef int) *graph {
	g := &graph{
		block:   block,
		m:       m,
		ef:      ef,
		entry:   -1,
		zero:    -1,
		waiting: make(map[int]struct{}),
		rng:     rand.New(rand.NewSource(rand.Int63())),
	}
	for _, slot := range block.slots {
		g.enqueue(slot)
	}
	return g
}

func (g *graph) enqueue(slot int) {
	for len(g.nodes) <= slot {
		g.nodes = append(g.nodes, graphNode{})
	}
	level := int(-math.Log(1-g.rng.Float64()) / math.Log(float64(g.m)))
	g.nodes[slot] = graphNode{level: level}
	g.waiting[slot] = struct{}{}
	g.queue = append(g.queue, slot)
}

// removed notes that the vector in slot was deleted.
func (g *graph) removed(slot int) {
	delete(g.waiting, slot)
	if g.nodes[slot].linked {
		g.dead++
	}
}

// take removes up to n waiting slots from the queue. They wait until apply.
func (g *graph) take(n int) []int {
	var out []int
	for len(g.queue) > 0 && len(out) < n {
		if _, ok := g.waiting[g.queue[0]]; ok {
			out = append(out, g.queue[0])
		}
		g.queue = g.queue[1:]
	}
	return out
}

// linkPlan is what plan worked out for one slot: its links in each layer.
type linkPlan struct {
	slot  int
	links [][]int32
	same  int // a slot with the same vector, or -1; there are no links then
}

// plan chooses the links of the i-th of slots. Earlier members of slots count as
// possible neighbours, as if they were linked already.
func (g *graph) plan(slots []int, i int) linkPlan {
	slot := slots[i]
	level := g.nodes[slot].level
	p := linkPlan{slot: slot, links: make([][]int32, level+1), same: -1}
	query := g.block.row(slot)

	top := -1
	var start []hit
	if g.entry >= 0 {
		top = g.nodes[g.entry].level
		start = g.descend(query, level)
	}
	for l := level; l >= 0; l-- {
		var near []hit
		if l <= top {
			near = g.searchLayer(query, start, g.ef, l, forLinks)
			if len(near) > 0 {
				start = append([]hit(nil), near...) // near is about to change
			}
		}
		for _, other := range slots[:i] {
			if g.nodes[other].level >= l && !g.block.dead[other] {
				near = append(near, hit{other, dot(query, g.block.row(other))})
			}
		}
		sortHits(near)
		if len(near) > 0 && slices.Equal(query, g.block.row(near[0].slot)) {
			return linkPlan{slot: slot, same: near[0].slot}
		}
		p.links[l] = g.choose(near, g.m)
	}
	return p
}

// apply attaches the planned slots that still wait.
func (g *graph) apply(plans []linkPlan) {
	for _, p := range plans {
		if _, ok := g.waiting[p.slot]; !ok {
			continue // deleted since it was planned
		}
		if allZero(g.block.row(p.slot)) { // scores do not tell zero vectors apart
			if p.same = g.zero; p.same < 0 {
				g.zero = p.slot
			}
		}
		if p.same >= 0 && !g.nodes[p.same].linked {
			g.queue = append(g.queue, p.slot) // its twin is gone: plan it again
			continue
		}
		delete(g.waiting, p.slot)
		node := &g.nodes[p.slot]
		node.linked = true
		g.linked++
		if p.same >= 0 {
			g.addTwin(p.same, p.slot)
			continue
		}
		node.links = p.links
		for l, links := range p.links {
			kept := links[:0]
			for _, n := range links {
				if g.nodes[n].linked && !g.nodes[n].twin {
					kept = append(kept, n)
				}
			}
			if len(kept) == 0 && l == 0 && g.entry >= 0 {
				kept = append(kept, int32(g.entry)) // never leave a node cut off
			}
			node.links[l] = kept
			for _, n := range kept {
				if l == 0 {
					g.nodes[n].inward++
				}
				g.addLink(int(n), int32(p.slot), l)
			}
		}
		if g.entry < 0 || node.level > g.nodes[g.entry].level {
			g.entry = p.slot
		}
	}
	if len(g.waiting) == 0 {
		g.queue = nil
	}
}

// addTwin makes slot reachable through the node that same is reachable through.
func (g *graph) addTwin(same, slot int) {
	for g.nodes[same].twin {
		same = int(g.nodes[same].twins[0])
	}
	g.nodes[same].twins = append(g.nodes[same].twins, int32(slot))
	g.nodes[slot].twin = true
	g.nodes[slot].twins = []int32{int32(same)}
}

func allZero(v []float32) bool {
	for _, x := range v {
		if x != 0 {
			return false
		}
	}
	return true
}

// addLink links from to to in layer l. A node may go over its limit by half
// before its links are cut back to it, because cutting back is slow.
func (g *graph) addLink(from int, to int32, l int) {
	limit := g.m
	if l == 0 {
		limit = 2 * g.m
		g.nodes[to].inward++
	}
	links := append(g.nodes[from].links[l], to)
	g.nodes[from].links[l] = links
	if len(links) <= limit+limit/2 {
		return
	}
	row := g.block.row(from)
	near := make([]hit, len(links))
	for i, n := range links {
		near[i] = hit{int(n), dot(row, g.block.row(int(n)))}
	}
	sortHits(near)
	kept := g.choose(near, limit)
	if l == 0 {
		for _, n := range links {
			g.nodes[n].inward--
		}
		for _, n := range kept {
			g.nodes[n].inward++
		}
		for _, n := range links { // a node nothing leads to could not be found
			if g.nodes[n].inward == 0 {
				g.nodes[n].inward++
				kept = append(kept, n)
			}
		}
	}
	g.nodes[from].links[l] = kept
}

// choose picks up to n of near, which is sorted best first. It prefers nodes that
// are closer to the target than to those already picked, so that links lead in
// different directions, and fills up with the best of the rest.
func (g *graph) choose(near []hit, n int) []int32 {
	picked := make([]int32, 0, n+1)
	var rest []int32
	for _, h := range near {
		if len(picked) == n {
			break
		}
		row, varied := g.block.row(h.slot), true
		for _, p := range picked {
			if dot(row, g.block.row(int(p))) >= h.score {
				varied = false
				break
			}
		}
		if varied {
			picked = append(picked, int32(h.slot))
		} else {
			rest = append(rest, int32(h.slot))
		}
	}
	return append(picked, rest[:min(len(rest), n-len(picked))]...)
}

// descend walks from the entry node to the best node found in the layer above level.
func (g *graph) descend(query []float32, level int) []hit {
	at := []hit{{g.entry, dot(query, g.block.row(g.entry))}}
	for l := g.nodes[g.entry].level; l > level; l-- {
		at = g.searchLayer(query, at, 1, l, forWalk)
	}
	return at
}

// search returns up to k live slots that are close to query, best first, using a
// shortlist of ef. It covers the waiting slots too.
func (g *graph) search(query []float32, k, ef int) []hit {
	var hits []hit
	if g.entry >= 0 {
		hits = g.searchLayer(query, g.descend(query, 0), max(k, ef), 0, forResults)
	}
	for slot := range g.waiting {
		hits = append(hits, hit{slot, dot(query, g.block.row(slot))})
	}
	if len(g.waiting) > 0 {
		sortHits(hits)
	}
	return hits[:min(k, len(hits))]
}

// purpose says which of the nodes it passes searchLayer returns.
type purpose int

const (
	forWalk    purpose = iota // all of them
	forLinks                  // live ones
	forResults                // live ones and live twins
)

// searchLayer explores layer l from start and returns the ef best slots it saw,
// best first.
func (g *graph) searchLayer(query []float32, start []hit, ef, l int, what purpose) []hit {
	seen, _ := g.visited.Get().(*visitedSet)
	if seen == nil {
		seen = &visitedSet{}
	}
	defer g.visited.Put(seen)
	seen.reset(len(g.nodes))

	var open hitQueue
	best := topK{k: ef}
	visit := func(slot int, score float32) {
		if len(best.hits) == ef && score <= best.hits[0].score {
			return
		}
		open.push(hit{slot, score})
		if what == forWalk || !g.block.dead[slot] {
			best.offer(slot, score)
		}
		if what == forResults {
			for _, twin := range g.nodes[slot].twins {
				if !g.block.dead[twin] {
					best.offer(int(twin), score)
				}
			}
		}
	}
	for _, h := range start {
		if seen.add(h.slot) {
			visit(h.slot, h.score)
		}
	}
	for len(open) > 0 {
		next := open.pop()
		if len(best.hits) == ef && next.score < best.hits[0].score {
			break
		}
		for _, n := range g.nodes[next.slot].links[l] {
			if seen.add(int(n)) {
				visit(int(n), dot(query, g.block.row(int(n))))
			}
		}
	}
	sortHits(best.hits)
	return best.hits
}

func sortHits(hits []hit) {
	sort.Slice(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
}

// visitedSet is a set of slots that empties without touching its memory.
type visitedSet struct {
	marks []uint32
	round uint32
}

func (v *visitedSet) reset(n int) {
	v.round++
	if len(v.marks) < n || v.round == 0 {
		v.marks = make([]uint32, n+n/4)
		v.round = 1
	}
}

// add reports whether slot was not in the set yet.
func (v *visitedSet) add(slot int) bool {
	if v.marks[slot] == v.round {
		return false
	}
	v.marks[slot] = v.round
	return true
}

// hitQueue is a heap with the best hit on top.
type hitQueue []hit

func (q *hitQueue) push(h hit) {
	s := append(*q, h)
	for i := len(s) - 1; i > 0; {
		parent := (i - 1) / 2
		if s[parent].score >= s[i].score {
			break
		}
		s[parent], s[i] = s[i], s[parent]
		i = parent
	}
	*q = s
}

func (q *hitQueue) pop() hit {
	s := *q
	top := s[0]
	last := len(s) - 1
	s[0] = s[last]
	s = s[:last]
	for i := 0; ; {
		child := 2*i + 1
		if child >= len(s) {
			break
		}
		if child+1 < len(s) && s[child+1].score > s[child].score {
			child++
		}
		if s[i].score >= s[child].score {
			break
		}
		s[i], s[child] = s[child], s[i]
		i = child
	}
	*q = s
	return top
}
