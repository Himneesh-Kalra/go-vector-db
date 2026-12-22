package db

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
	"github.com/Himneesh-Kalra/go-vector-db/server/search"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
)

func setupDB(t *testing.T) {
	t.Helper()
	storage.DataDir = t.TempDir()
	storage.ResetForTest()
	UseBrute()
}

func TestConcurrentInsertsAllReachDisk(t *testing.T) {
	for round := 0; round < 5; round++ {
		setupDB(t)
		var wg sync.WaitGroup
		for i := 0; i < 50; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				if err := InsertVector("t", models.Vector{ID: fmt.Sprint(i), Values: []float32{1, 2}}); err != nil {
					t.Error(err)
				}
			}(i)
		}
		wg.Wait()

		data, err := os.ReadFile(filepath.Join(storage.DataDir, "t.json"))
		if err != nil {
			t.Fatal(err)
		}
		var onDisk map[string]models.Vector
		if err := json.Unmarshal(data, &onDisk); err != nil {
			t.Fatal(err)
		}
		if len(onDisk) != 50 {
			t.Fatalf("round %d: %d of 50 acknowledged inserts are on disk", round, len(onDisk))
		}
	}
}

// pausingSearcher holds the first search between copying the table and building the index.
type pausingSearcher struct {
	*search.LSHSearch
	once             sync.Once
	copied, inserted chan struct{}
}

func (p *pausingSearcher) TopK(query []float32, k int, name string, table map[string]models.Vector) []search.Result {
	p.once.Do(func() {
		close(p.copied)
		select {
		case <-p.inserted:
		case <-time.After(300 * time.Millisecond): // the insert is correctly blocked
		}
	})
	return p.LSHSearch.TopK(query, k, name, table)
}

func TestInsertDuringFirstSearchIsIndexed(t *testing.T) {
	setupDB(t)
	if err := InsertVector("t", models.Vector{ID: "old", Values: []float32{1, 0.01}}); err != nil {
		t.Fatal(err)
	}
	p := &pausingSearcher{
		LSHSearch: search.NewLSHSearch(1, 1, 0),
		copied:    make(chan struct{}),
		inserted:  make(chan struct{}),
	}
	Searcher = p

	searched := make(chan struct{})
	go func() {
		defer close(searched)
		SearchTopK([]float32{1, 0}, 1, "t")
	}()
	<-p.copied
	if err := InsertVector("t", models.Vector{ID: "new", Values: []float32{1, 0}}); err != nil {
		t.Fatal(err)
	}
	close(p.inserted)
	<-searched

	got := SearchTopK([]float32{1, 0}, 1, "t")
	if len(got) != 1 || got[0].ID != "new" {
		t.Fatalf("inserted vector missing from the index, got %+v", got)
	}
}
