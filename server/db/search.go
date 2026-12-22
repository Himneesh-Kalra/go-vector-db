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
func useLoaded(s search.Loader) {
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
