package search

import (
	"log"
	"runtime"
	"sync"
	"time"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

// HNSWOptions tunes an HNSWSearch. A zero field gets its default.
type HNSWOptions struct {
	M              int // links per vector and layer (16)
	EfConstruction int // shortlist while inserting (200)
	EfSearch       int // shortlist while searching, raised to k if that is larger (64)
	MinVectors     int // smaller tables are searched exactly, without a graph (20000)
	Workers        int // goroutines that build graphs (half the processors)
}

func orDefault(v *int, def int) {
	if *v <= 0 {
		*v = def
	}
}

// HNSWSearch finds near neighbours by walking a graph, which stays fast as a table
// grows but can miss some. The graph is built in the background. Vectors that are
// not in it yet are compared one by one, so every change shows in the next search.
//
// The same rules hold for its callers as for those of ExactSearch.
type HNSWSearch struct {
	opts HNSWOptions
	done sync.WaitGroup

	mu     sync.Mutex // guards the fields below; may be held while taking a table's lock, not the reverse
	wake   *sync.Cond // signalled when busy or closed changes
	tables map[string]*hnswTable
	busy   map[*hnswTable]struct{} // tables that may have slots to link
	closed bool
}

type hnswTable struct {
	name string

	mu    sync.RWMutex // guards everything below
	block *vectorBlock // nil until the table is loaded
	graph *graph       // nil while the table is small
	next  *graph       // the replacement for graph while it is being built
	began time.Time    // when the build in progress began; zero if there is none
}

func NewHNSWSearch(opts HNSWOptions) *HNSWSearch {
	orDefault(&opts.M, 16)
	orDefault(&opts.EfConstruction, 200)
	orDefault(&opts.EfSearch, 64)
	orDefault(&opts.MinVectors, 20_000)
	orDefault(&opts.Workers, max(1, runtime.GOMAXPROCS(0)/2))
	opts.M = max(opts.M, 2)
	s := &HNSWSearch{
		opts:   opts,
		tables: make(map[string]*hnswTable),
		busy:   make(map[*hnswTable]struct{}),
	}
	s.wake = sync.NewCond(&s.mu)
	s.done.Add(1)
	go s.build()
	return s
}

// Close stops the builder. Searches and changes keep working.
func (s *HNSWSearch) Close() {
	s.mu.Lock()
	s.closed = true
	s.wake.Broadcast()
	s.mu.Unlock()
	s.done.Wait()
}

func (s *HNSWSearch) table(name string) *hnswTable {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tables[name]
	if t == nil {
		t = &hnswTable{name: name}
		s.tables[name] = t
	}
	return t
}

// Waiting returns how many vectors of a table are still to be linked.
func (s *HNSWSearch) Waiting(name string) int {
	t := s.table(name)
	t.mu.RLock()
	defer t.mu.RUnlock()
	n := 0
	for _, g := range []*graph{t.graph, t.next} {
		if g != nil {
			n += len(g.waiting)
		}
	}
	return n
}

// Load prepares a table ahead of its first search. See Loader.
func (s *HNSWSearch) Load(name string, vectors map[string]models.Vector) bool {
	t := s.table(name)
	t.mu.Lock()
	load := t.block == nil
	if load {
		t.block = loadBlock(vectors)
		s.adjustLocked(t)
	}
	t.mu.Unlock()
	s.notify(t)
	return load
}

func (s *HNSWSearch) TopK(query []float32, k int, tableName string, table map[string]models.Vector) []Result {
	if k <= 0 || len(query) == 0 || len(table) == 0 {
		return []Result{}
	}
	t := s.table(tableName)
	t.mu.RLock()
	if t.block == nil {
		t.mu.RUnlock()
		s.Load(tableName, table)
		t.mu.RLock()
	}
	defer t.mu.RUnlock()

	// The block holds one vector size. An imported table can hold others.
	if t.block == nil || t.block.dim != len(query) {
		return BruteSearch{}.TopK(query, k, tableName, table)
	}
	unit := make([]float32, len(query))
	unitInto(unit, query)

	// Scan everything if most vectors are not linked yet, or most are asked for.
	live := len(t.block.slots)
	if g := t.graph; g != nil && len(g.waiting) < g.linked && k <= live/4 {
		if hits := g.search(unit, k, s.opts.EfSearch); len(hits) == k {
			return t.block.results(hits, table)
		}
	}
	return t.block.results(t.block.search(unit, k), table)
}

// TopKAmong compares the query with every vector in ids, so it never misses any.
func (s *HNSWSearch) TopKAmong(query []float32, k int, tableName string, table map[string]models.Vector, ids []string) []Result {
	if k <= 0 || len(query) == 0 || len(ids) == 0 {
		return []Result{}
	}
	t := s.table(tableName)
	t.mu.RLock()
	if t.block == nil {
		t.mu.RUnlock()
		s.Load(tableName, table)
		t.mu.RLock()
	}
	defer t.mu.RUnlock()
	if t.block == nil || t.block.dim != len(query) {
		return BruteSearch{}.TopKAmong(query, k, tableName, table, ids)
	}
	unit := make([]float32, len(query))
	unitInto(unit, query)
	return t.block.results(t.block.searchAmong(unit, k, ids), table)
}

func (s *HNSWSearch) Upsert(tableName string, vec models.Vector) {
	t := s.table(tableName)
	t.mu.Lock()
	switch {
	case t.block == nil: // loaded whole by the next search
	case len(vec.Values) != t.block.dim:
		t.resetLocked() // the table may be changing size: start again
	default:
		t.removedLocked(vec.ID)
		slot := t.block.set(vec.ID, vec.Values)
		for _, g := range []*graph{t.graph, t.next} {
			if g != nil {
				g.enqueue(slot)
			}
		}
		s.adjustLocked(t)
	}
	t.mu.Unlock()
	s.notify(t)
}

func (s *HNSWSearch) Delete(tableName string, id string) {
	t := s.table(tableName)
	t.mu.Lock()
	if t.block != nil {
		t.removedLocked(id)
		t.block.remove(id)
		if len(t.block.slots) == 0 {
			t.resetLocked() // the table may next hold a different vector size
		}
		s.adjustLocked(t)
	}
	t.mu.Unlock()
	s.notify(t)
}

func (s *HNSWSearch) ResetTable(tableName string) {
	t := s.table(tableName)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.resetLocked()
}

func (t *hnswTable) resetLocked() {
	t.block, t.graph, t.next, t.began = nil, nil, nil, time.Time{}
}

// removedLocked tells the graphs that the vector id is about to leave its slot.
func (t *hnswTable) removedLocked(id string) {
	slot, ok := t.block.slots[id]
	if !ok {
		return
	}
	for _, g := range []*graph{t.graph, t.next} {
		if g != nil {
			g.removed(slot)
		}
	}
}

// adjustLocked starts, replaces or drops the graph as the table's state calls for.
func (s *HNSWSearch) adjustLocked(t *hnswTable) {
	if t.block == nil {
		return
	}
	live := len(t.block.slots)
	switch g := t.graph; {
	case g == nil && live >= s.opts.MinVectors:
		t.block.keepDead = true
		t.graph = newGraph(t.block, s.opts.M, s.opts.EfConstruction)
		t.began = time.Now()
	case g != nil && live < s.opts.MinVectors/2:
		t.graph, t.next, t.began = nil, nil, time.Time{}
		t.block.keepDead = false
		t.block.freeDead(nil)
	case g != nil && t.next == nil && g.dead*5 > g.linked:
		t.next = newGraph(t.block, s.opts.M, s.opts.EfConstruction)
		t.began = time.Now()
	}
}

// notify wakes the builder if t has slots to link. The caller must not hold t.mu.
func (s *HNSWSearch) notify(t *hnswTable) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.busy[t]; !ok && t.hasWork() {
		s.busy[t] = struct{}{}
		s.wake.Signal()
	}
}

func (t *hnswTable) hasWork() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.graph != nil && len(t.graph.queue) > 0 || t.next != nil
}

// build links waiting slots until Close, taking turns between tables.
func (s *HNSWSearch) build() {
	defer s.done.Done()
	for {
		s.mu.Lock()
		for len(s.busy) == 0 && !s.closed {
			s.wake.Wait()
		}
		if s.closed {
			s.mu.Unlock()
			return
		}
		tables := make([]*hnswTable, 0, len(s.busy))
		for t := range s.busy {
			if t.hasWork() {
				tables = append(tables, t)
			} else {
				delete(s.busy, t)
			}
		}
		s.mu.Unlock()
		for _, t := range tables {
			s.buildSome(t)
		}
	}
}

// buildSome links one small batch of t's slots. Searches run alongside the
// planning, which is the slow part, and wait only while the links are attached.
func (s *HNSWSearch) buildSome(t *hnswTable) {
	t.mu.Lock()
	g := t.graph
	if g != nil && len(g.queue) == 0 {
		g = t.next
	}
	if g == nil {
		t.mu.Unlock()
		return
	}
	slots := g.take(2 * s.opts.Workers)
	t.mu.Unlock()

	plans := make([]linkPlan, len(slots))
	t.mu.RLock()
	// A dropped graph's block may be reusing its slots, so do not even plan for it.
	if t.graph == g || t.next == g {
		var wg sync.WaitGroup
		for w := 0; w < min(s.opts.Workers, len(slots)); w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := w; i < len(slots); i += s.opts.Workers {
					plans[i] = g.plan(slots, i)
				}
			}()
		}
		wg.Wait()
	}
	t.mu.RUnlock()

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.graph != g && t.next != g {
		return
	}
	g.apply(plans)
	if len(g.waiting) > 0 {
		return
	}
	if g == t.next {
		t.graph, t.next = g, nil
		t.block.freeDead(g)
	}
	if t.next == nil && !t.began.IsZero() {
		log.Printf("Table %s: HNSW graph of %d vectors ready after %v", t.name, g.linked, time.Since(t.began).Round(time.Millisecond))
		t.began = time.Time{}
	}
	s.adjustLocked(t)
}
