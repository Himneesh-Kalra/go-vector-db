package db

import (
	"sync"

	"github.com/Himneesh-Kalra/go-vector-db/server/config"
	"github.com/Himneesh-Kalra/go-vector-db/server/models"
	"github.com/Himneesh-Kalra/go-vector-db/server/search"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
)

var (
	mu       sync.RWMutex
	LSH      *search.LSHSearch
	Searcher search.VectorSearch = search.NewExactSearch() // default
)

func UseLSH(dim int) {
	mu.Lock()
	defer mu.Unlock()
	l := config.AppConfig.LSHL
	k := config.AppConfig.LSHK
	LSH = search.NewLSHSearch(l, k, dim)
	Searcher = LSH
}

// UseExact switches to exact search.
func UseExact() { useLoaded(search.NewExactSearch()) }

// UseHNSW switches to HNSW search. Graphs of large tables are built in the
// background; until one is ready, its table is searched exactly.
func UseHNSW() {
	useLoaded(search.NewHNSWSearch(search.HNSWOptions{
		M:              config.AppConfig.HNSWM,
		EfConstruction: config.AppConfig.HNSWEfConstruction,
		EfSearch:       config.AppConfig.HNSWEfSearch,
	}))
}

// useLoaded switches to s after loading every stored table into it, so that no
// search has to wait for that.
func useLoaded(s interface {
	search.VectorSearch
	Load(table string, vectors map[string]models.Vector)
}) {
	for _, name := range storage.TableNames() {
		storage.View(name, func(vectors map[string]models.Vector) {
			s.Load(name, vectors)
		})
	}
	mu.Lock()
	defer mu.Unlock()
	Searcher = s
}

func currentSearcher() search.VectorSearch {
	mu.RLock()
	defer mu.RUnlock()
	return Searcher
}

// InsertVector persists the vector and updates the active search index with it.
func InsertVector(table string, vec models.Vector) error {
	return storage.PutBatch(table, []models.Vector{vec}, func(stored []models.Vector) {
		if updater, ok := currentSearcher().(search.IndexUpdater); ok {
			for _, vec := range stored {
				updater.Upsert(table, vec)
			}
		}
	})
}

// DeleteVector deletes the vector from storage and removes it from the active search index.
func DeleteVector(table string, id string) (bool, error) {
	return storage.Delete(table, id, func() {
		if updater, ok := currentSearcher().(search.IndexUpdater); ok {
			updater.Delete(table, id)
		}
	})
}

// SearchTopK returns the k stored vectors most similar to query, best first. The
// Values of the results are shared with storage and must not be modified.
func SearchTopK(query []float32, k int, table string) []search.Result {
	if k <= 0 || len(query) == 0 {
		return []search.Result{}
	}
	var results []search.Result
	storage.View(table, func(vectors map[string]models.Vector) {
		results = currentSearcher().TopK(query, k, table, vectors)
	})
	return results
}
