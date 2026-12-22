package db

import (
	"fmt"
	"math/rand"
	"sync"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
	"github.com/Himneesh-Kalra/go-vector-db/server/search"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
)

// Writers, deleters and searchers share two tables while graphs are built,
// rebuilt and dropped. Each writer owns its IDs, so it knows what must be there.
func TestHNSWUnderConcurrentUse(t *testing.T) {
	storage.DataDir = t.TempDir()
	storage.ResetForTest()
	hnsw := search.NewHNSWSearch(search.HNSWOptions{MinVectors: 200})
	defer hnsw.Close()
	Searcher = hnsw
	defer UseExact()

	const dim, writers, steps = 12, 8, 350
	random := func(r *rand.Rand) []float32 {
		v := make([]float32, dim)
		for i := range v {
			v[i] = float32(r.NormFloat64())
		}
		return v
	}
	seedRand := rand.New(rand.NewSource(99))
	for _, table := range []string{"a", "b"} {
		seed := make([]models.Vector, 600)
		for i := range seed {
			seed[i] = models.Vector{ID: fmt.Sprint("seed", i), Values: random(seedRand)}
		}
		if err := storage.PutBatch(table, seed, nil); err != nil {
			t.Fatal(err)
		}
	}

	stop := make(chan struct{})
	var searchers, writing sync.WaitGroup
	for i := 0; i < 4; i++ {
		searchers.Add(1)
		go func(r *rand.Rand) {
			defer searchers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				got := SearchTopK(random(r), 10, []string{"a", "b"}[r.Intn(2)])
				if len(got) != 10 {
					t.Errorf("search returned %d results", len(got))
					return
				}
				for _, g := range got {
					if len(g.Values) != dim {
						t.Errorf("result %q has no stored vector", g.ID)
						return
					}
				}
			}
		}(rand.New(rand.NewSource(int64(i))))
	}
	for w := 0; w < writers; w++ {
		writing.Add(1)
		go func(w int) {
			defer writing.Done()
			r := rand.New(rand.NewSource(int64(100 + w)))
			table := []string{"a", "b"}[w%2]
			for i := 0; i < steps; i++ {
				id := fmt.Sprintf("w%d-%d", w, r.Intn(60))
				vec := models.Vector{ID: id, Values: random(r)}
				if err := InsertVector(table, vec); err != nil {
					t.Error(err)
					return
				}
				if got := SearchTopK(vec.Values, 1, table); len(got) != 1 || got[0].ID != id {
					t.Errorf("%s not found right after its insert: %+v", id, got)
				}
				if r.Intn(2) == 0 {
					if ok, err := DeleteVector(table, id); !ok || err != nil {
						t.Errorf("delete %s: %v %v", id, ok, err)
					}
					if got := SearchTopK(vec.Values, 1, table); len(got) == 1 && got[0].ID == id {
						t.Errorf("%s returned after its delete", id)
					}
				}
			}
		}(w)
	}
	writing.Wait()
	close(stop)
	searchers.Wait()
}
