package db

import (
	"fmt"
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
	UseExact()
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

		if err := storage.LoadAll(); err != nil {
			t.Fatal(err)
		}
		onDisk, _ := storage.GetTable("t")
		if len(onDisk) != 50 {
			t.Fatalf("round %d: %d of 50 acknowledged inserts are on disk", round, len(onDisk))
		}
	}
}

// pausingSearcher holds the first search before it builds the index.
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

// Search must not copy the table: its memory use may not grow with table size.
func TestSearchDoesNotCopyTheTable(t *testing.T) {
	setupDB(t)
	vecs := make([]models.Vector, 200)
	for i := range vecs {
		vecs[i] = models.Vector{ID: fmt.Sprint(i), Values: make([]float32, 4096)}
		vecs[i].Values[i] = 1
	}
	if err := storage.PutBatch("t", vecs, nil); err != nil {
		t.Fatal(err)
	}
	query := make([]float32, 4096)
	query[0] = 1
	perSearch := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			SearchTopK(query, 1, "t")
		}
	}).AllocedBytesPerOp()
	if tableSize := int64(200 * 4096 * 4); perSearch > tableSize/10 {
		t.Fatalf("one search allocates %d bytes, the table is %d", perSearch, tableSize)
	}
}
