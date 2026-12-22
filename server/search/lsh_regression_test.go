package search

import (
	"fmt"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

func TestWrongSizedQueryDoesNotPoisonIndex(t *testing.T) {
	lsh := NewLSHSearch(5, 6, 0)
	table := createSampleVectors()
	lsh.TopK([]float32{1, 0}, 1, "t", table) // wrong size, first query
	lsh.TopK([]float32{1, 0, 0, 0}, 1, "t", table)

	idx := lsh.tables["t"]
	if idx == nil || idx.dim != 4 || len(idx.idHashes) != 4 {
		t.Fatalf("index not built from stored vectors: %+v", idx)
	}
}

func TestDeletingLastVectorDropsIndex(t *testing.T) {
	lsh := NewLSHSearch(5, 6, 0)
	lsh.indexTable("t", map[string]models.Vector{"a": {ID: "a", Values: []float32{1, 0}}})
	lsh.Delete("t", "a")
	if _, ok := lsh.tables["t"]; ok {
		t.Fatal("empty index kept, so the table stays tied to its old vector size")
	}
}

func TestTopKReturnsKResults(t *testing.T) {
	table := map[string]models.Vector{}
	for i := 0; i < 20; i++ {
		id := fmt.Sprint(i)
		table[id] = models.Vector{ID: id, Values: []float32{float32(i%5) - 2, float32(i%7) - 3, float32(i%3) - 1, 1}}
	}
	for run := 0; run < 100; run++ {
		got := NewLSHSearch(5, 6, 0).TopK([]float32{1, 1, 1, 1}, 10, "t", table)
		if len(got) != 10 {
			t.Fatalf("run %d: got %d results, want 10", run, len(got))
		}
	}
}
