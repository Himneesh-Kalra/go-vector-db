package search

import (
	"math"
	"math/rand"
	"sort"
	"sync"
	"time"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
	"github.com/Himneesh-Kalra/go-vector-db/server/utils"
)

const (
	defaultLSHL = 5
	defaultLSHK = 6
	maxLSHK     = 64
)

type lshTableIndex struct {
	dim      int
	planes   [][][]float32
	buckets  []map[uint64]map[string]struct{}
	idHashes map[string][]uint64
}

// LSHSearch implements race-safe, per-table random-hyperplane LSH for cosine similarity.
// Each table owns its own dimension, hyperplanes, and hash buckets, so tables with
// different vector dimensions never corrupt one another.
type LSHSearch struct {
	K   int // number of hyperplanes (bits) per hash table, clamped to [1, 64]
	L   int // number of hash tables, minimum 1
	Dim int // default dimension hint (0 means infer per table)

	mu     sync.RWMutex
	tables map[string]*lshTableIndex
	rng    *rand.Rand
}

func NewLSHSearch(L int, K int, dim int) *LSHSearch {
	if L <= 0 {
		L = defaultLSHL
	}
	if K <= 0 {
		K = defaultLSHK
	}
	if K > maxLSHK {
		K = maxLSHK
	}
	if dim < 0 {
		dim = 0
	}

	return &LSHSearch{
		L:      L,
		K:      K,
		Dim:    dim,
		tables: make(map[string]*lshTableIndex),
		rng:    rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func (l *LSHSearch) generatePlanesLocked(dim int) [][][]float32 {
	planes := make([][][]float32, l.L)
	for i := 0; i < l.L; i++ {
		planes[i] = make([][]float32, l.K)
		for j := 0; j < l.K; j++ {
			vec := make([]float32, dim)
			totalNorm := float64(0)
			for d := 0; d < dim; d++ {
				v := l.rng.NormFloat64()
				vec[d] = float32(v)
				totalNorm += v * v
			}
			if totalNorm > 1e-9 {
				normFactor := float32(1.0 / math.Sqrt(totalNorm))
				for d := 0; d < dim; d++ {
					vec[d] *= normFactor
				}
			}
			planes[i][j] = vec
		}
	}
	return planes
}

func (l *LSHSearch) newTableIndexLocked(dim int) *lshTableIndex {
	buckets := make([]map[uint64]map[string]struct{}, l.L)
	for i := range buckets {
		buckets[i] = make(map[uint64]map[string]struct{})
	}
	return &lshTableIndex{
		dim:      dim,
		planes:   l.generatePlanesLocked(dim),
		buckets:  buckets,
		idHashes: make(map[string][]uint64),
	}
}

func (idx *lshTableIndex) computeHashes(normalizedVec []float32, L, K int) []uint64 {
	hashes := make([]uint64, L)
	for ti := 0; ti < L; ti++ {
		var sig uint64
		for hi := 0; hi < K; hi++ {
			if utils.Dot(normalizedVec, idx.planes[ti][hi]) >= 0 {
				sig |= 1 << uint(hi)
			}
		}
		hashes[ti] = sig
	}
	return hashes
}

func (idx *lshTableIndex) removeID(id string) {
	oldHashes, ok := idx.idHashes[id]
	if !ok {
		return
	}
	for ti, sig := range oldHashes {
		if bucket, exists := idx.buckets[ti][sig]; exists {
			delete(bucket, id)
			if len(bucket) == 0 {
				delete(idx.buckets[ti], sig)
			}
		}
	}
	delete(idx.idHashes, id)
}

func (idx *lshTableIndex) upsert(vec models.Vector, L, K int) {
	if len(vec.Values) != idx.dim {
		return
	}
	idx.removeID(vec.ID)
	normalized := normalizeVector(vec.Values)
	hashes := idx.computeHashes(normalized, L, K)
	for ti, sig := range hashes {
		if idx.buckets[ti][sig] == nil {
			idx.buckets[ti][sig] = make(map[string]struct{})
		}
		idx.buckets[ti][sig][vec.ID] = struct{}{}
	}
	idx.idHashes[vec.ID] = hashes
}

// indexTable builds (or rebuilds) the LSH index for a single table.
func (l *LSHSearch) indexTable(table string, vectors map[string]models.Vector) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buildTableLocked(table, vectors)
}

func (l *LSHSearch) buildTableLocked(table string, vectors map[string]models.Vector) *lshTableIndex {
	// The size comes from the stored vectors, never from a query.
	dim := models.DominantDim(vectors, "")
	if dim == 0 {
		return nil
	}

	idx := l.newTableIndexLocked(dim)
	for id, vec := range vectors {
		if vec.ID == "" {
			vec.ID = id
		}
		idx.upsert(vec, l.L, l.K)
	}
	l.tables[table] = idx
	return idx
}

// Upsert incrementally inserts or updates a single vector in the table's LSH index.
// If the table is not yet indexed, it is skipped until first query or build.
func (l *LSHSearch) Upsert(tableName string, vec models.Vector) {
	if len(vec.Values) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	idx, ok := l.tables[tableName]
	if !ok {
		return
	}
	if idx.dim != len(vec.Values) {
		return
	}
	idx.upsert(vec, l.L, l.K)
}

// Delete removes a vector ID from the table's LSH index without leaving ghost entries.
func (l *LSHSearch) Delete(tableName string, id string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	idx, ok := l.tables[tableName]
	if !ok {
		return
	}
	idx.removeID(id)
	if len(idx.idHashes) == 0 {
		delete(l.tables, tableName) // the table may next hold a different vector size
	}
}

// ResetTable drops a table's cached LSH index so it will be rebuilt on the next query.
func (l *LSHSearch) ResetTable(tableName string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.tables, tableName)
}

func (l *LSHSearch) TopK(query []float32, k int, tableName string, table map[string]models.Vector) []Result {
	if k <= 0 || len(query) == 0 || len(table) == 0 {
		return []Result{}
	}

	normQuery := normalizeVector(query)

	// Acquire read lock first for the fast path.
	l.mu.RLock()
	idx, ok := l.tables[tableName]
	var candidates map[string]struct{}
	if ok && idx.dim == len(normQuery) {
		candidates = l.queryCandidatesLocked(idx, normQuery)
		l.mu.RUnlock()
	} else {
		l.mu.RUnlock()
		// Slow path: index the table if missing, or fall back to brute force if dim differs.
		if !ok {
			l.mu.Lock()
			idx, ok = l.tables[tableName]
			if !ok {
				idx = l.buildTableLocked(tableName, table)
			}
			if idx != nil && idx.dim == len(normQuery) {
				candidates = l.queryCandidatesLocked(idx, normQuery)
			}
			l.mu.Unlock()
		}
		if idx == nil || idx.dim != len(normQuery) {
			return BruteSearch{}.TopK(normQuery, k, tableName, table)
		}
	}

	results := make([]Result, 0, len(candidates))
	for id := range candidates {
		vec, exists := table[id]
		if !exists || len(vec.Values) != len(normQuery) {
			continue
		}
		score := utils.CosineSimilarity(normQuery, vec.Values)
		results = append(results, Result{
			ID:     id,
			Score:  score,
			Values: vec.Values,
		})
	}
	// Too few candidates to answer the query: scan the whole table.
	if len(results) < min(k, len(table)) {
		return BruteSearch{}.TopK(normQuery, k, tableName, table)
	}

	sort.Slice(results, func(i int, j int) bool {
		return results[i].Score > results[j].Score
	})
	if len(results) > k {
		return results[:k]
	}
	return results
}

func (l *LSHSearch) queryCandidatesLocked(idx *lshTableIndex, normQuery []float32) map[string]struct{} {
	hashes := idx.computeHashes(normQuery, l.L, l.K)
	candidates := make(map[string]struct{})
	for ti, sig := range hashes {
		if ids, exists := idx.buckets[ti][sig]; exists {
			for id := range ids {
				candidates[id] = struct{}{}
			}
		}
	}
	return candidates
}

func normalizeVector(vec []float32) []float32 {
	var normSq float64
	for _, v := range vec {
		normSq += float64(v) * float64(v)
	}
	norm := math.Sqrt(normSq)
	if norm < 1e-6 {
		out := make([]float32, len(vec))
		copy(out, vec)
		return out
	}
	normalized := make([]float32, len(vec))
	for i, v := range vec {
		normalized[i] = float32(float64(v) / norm)
	}
	return normalized
}
