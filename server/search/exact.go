package search

import (
	"sync"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

// ExactSearch compares a query with every vector of a table, so it always finds
// the true nearest ones. It keeps its own copy of each table, laid out for speed.
//
// The caller must not change a table while it is being searched or loaded, and
// must report every change with Upsert or Delete.
type ExactSearch struct {
	mu     sync.Mutex // guards tables, not the tables themselves
	tables map[string]*exactTable
}

type exactTable struct {
	mu    sync.RWMutex // guards block
	block *vectorBlock // nil until the table is loaded
}

func NewExactSearch() *ExactSearch {
	return &ExactSearch{tables: make(map[string]*exactTable)}
}

func (s *ExactSearch) table(name string) *exactTable {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tables[name]
	if t == nil {
		t = &exactTable{}
		s.tables[name] = t
	}
	return t
}

// block returns a table's block, or nil if the table is not loaded.
func (s *ExactSearch) block(name string) *vectorBlock {
	t := s.table(name)
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.block
}

// Load prepares a table ahead of its first search. See Loader.
func (s *ExactSearch) Load(name string, vectors map[string]models.Vector) bool {
	t := s.table(name)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.block != nil {
		return false
	}
	t.block = loadBlock(vectors)
	return true
}

func (s *ExactSearch) TopK(query []float32, k int, tableName string, table map[string]models.Vector) []Result {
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
	return t.block.results(t.block.search(unit, k), table)
}

// TopKAmong compares the query with every vector in ids, so it never misses any.
func (s *ExactSearch) TopKAmong(query []float32, k int, tableName string, table map[string]models.Vector, ids []string) []Result {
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

func (s *ExactSearch) Upsert(tableName string, vec models.Vector) {
	t := s.table(tableName)
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.block == nil: // loaded whole by the next search
	case len(vec.Values) != t.block.dim:
		t.block = nil // the table may be changing size: start again
	default:
		t.block.set(vec.ID, vec.Values)
	}
}

func (s *ExactSearch) Delete(tableName string, id string) {
	t := s.table(tableName)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.block == nil {
		return
	}
	t.block.remove(id)
	if len(t.block.slots) == 0 {
		t.block = nil // the table may next hold a different vector size
	}
}

func (s *ExactSearch) ResetTable(tableName string) {
	t := s.table(tableName)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.block = nil
}
