package search

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

// TopKAmong must agree with a plain scan of the chosen vectors.
func TestSubsetSearchMatchesBruteForce(t *testing.T) {
	const dim, size = 16, 12_000
	r := rand.New(rand.NewSource(3))
	random := func() []float32 {
		v := make([]float32, dim)
		for i := range v {
			v[i] = float32(r.NormFloat64())
		}
		return v
	}
	vectors := make(map[string]models.Vector)
	for i := 0; i < size; i++ {
		id := fmt.Sprint(i)
		vectors[id] = models.Vector{ID: id, Values: random()}
	}
	vectors["odd"] = models.Vector{ID: "odd", Values: []float32{1, 2, 3}} // as in an imported table

	hnsw := NewHNSWSearch(HNSWOptions{MinVectors: 1000})
	defer hnsw.Close()
	for name, s := range map[string]SubsetSearcher{"exact": NewExactSearch(), "hnsw": hnsw} {
		s.TopK(random(), 1, "t", vectors) // loads the table
		for i := 0; i < 500; i++ {        // moves vectors to other slots
			id := fmt.Sprint(r.Intn(size))
			vectors[id] = models.Vector{ID: id, Values: random()}
			s.(IndexUpdater).Upsert("t", vectors[id])
		}
		for _, n := range []int{0, 1, 7, 300, size} {
			ids := []string{"odd"}
			chosen := map[string]models.Vector{"odd": vectors["odd"]}
			for _, i := range r.Perm(size)[:n] {
				id := fmt.Sprint(i)
				ids = append(ids, id)
				chosen[id] = vectors[id]
			}
			for _, query := range [][]float32{random(), {3, 2, 1}} {
				got := s.TopKAmong(query, 10, "t", vectors, ids)
				want := BruteSearch{}.TopK(query, 10, "t", chosen)
				if len(got) != len(want) {
					t.Fatalf("%s, %d chosen: got %d results, want %d", name, n, len(got), len(want))
				}
				for i := range got {
					if _, ok := chosen[got[i].ID]; !ok {
						t.Fatalf("%s, %d chosen: %s was not chosen", name, n, got[i].ID)
					}
					if d := got[i].Score - want[i].Score; d > 1e-5 || d < -1e-5 {
						t.Fatalf("%s, %d chosen, rank %d: score %v, want %v", name, n, i, got[i].Score, want[i].Score)
					}
				}
			}
		}
	}
}
