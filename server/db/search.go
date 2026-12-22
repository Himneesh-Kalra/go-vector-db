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
	Brute                        = search.BruteSearch{}
	LSH      *search.LSHSearch
	Searcher search.VectorSearch = Brute // default
)

func UseLSH(dim int) {
	mu.Lock()
	defer mu.Unlock()
	l := config.AppConfig.LSHL
	k := config.AppConfig.LSHK
	LSH = search.NewLSHSearch(l, k, dim)
	Searcher = LSH
}

func UseBrute() {
	mu.Lock()
	defer mu.Unlock()
	Searcher = Brute
}

func currentSearcher() search.VectorSearch {
	mu.RLock()
	defer mu.RUnlock()
	if Searcher == nil {
		return Brute
	}
	return Searcher
}

var tableLocks sync.Map // table name -> *sync.RWMutex

// tableLock orders writes to a table against each other and against searches, so
// the file on disk and the search index cannot fall behind the in-memory table.
func tableLock(table string) *sync.RWMutex {
	lock, _ := tableLocks.LoadOrStore(table, &sync.RWMutex{})
	return lock.(*sync.RWMutex)
}

// InsertVector persists the vector to storage and incrementally updates the active search index.
func InsertVector(table string, vec models.Vector) error {
	lock := tableLock(table)
	lock.Lock()
	defer lock.Unlock()

	if err := storage.InsertVector(table, vec); err != nil {
		return err
	}
	if updater, ok := currentSearcher().(search.IndexUpdater); ok {
		updater.Upsert(table, vec)
	}
	return nil
}

// DeleteVector deletes the vector from storage and removes it from the active search index.
func DeleteVector(table string, id string) (bool, error) {
	lock := tableLock(table)
	lock.Lock()
	defer lock.Unlock()

	deleted, err := storage.DeleteVector(table, id)
	if err != nil || !deleted {
		return deleted, err
	}
	if updater, ok := currentSearcher().(search.IndexUpdater); ok {
		updater.Delete(table, id)
	}
	return true, nil
}

func SearchTopK(query []float32, k int, table string) []search.Result {
	if k <= 0 || len(query) == 0 {
		return []search.Result{}
	}
	lock := tableLock(table)
	lock.RLock()
	defer lock.RUnlock()

	tableData, ok := storage.GetTable(table)
	if !ok {
		return nil
	}
	return currentSearcher().TopK(query, k, table, tableData)
}
