package db

import (
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
	"github.com/Himneesh-Kalra/go-vector-db/server/search"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
)

func ids(results []search.Result) (out []string) {
	for _, r := range results {
		out = append(out, r.ID)
	}
	return out
}

func TestExactSearchFollowsWrites(t *testing.T) {
	storage.DataDir = t.TempDir()
	storage.ResetForTest()
	if err := storage.InsertVector("t", models.Vector{ID: "old", Values: []float32{0, 1}}); err != nil {
		t.Fatal(err)
	}
	UseExact() // loads what is already stored

	if err := InsertVector("t", models.Vector{ID: "new", Values: []float32{1, 0}}); err != nil {
		t.Fatal(err)
	}
	if err := InsertVector("t", models.Vector{ID: "bad", Values: []float32{1, 0, 0}}); err == nil {
		t.Fatal("wrong size was accepted")
	}
	if got := ids(SearchTopK([]float32{1, 0}, 5, "t")); len(got) != 2 || got[0] != "new" {
		t.Fatalf("got %v, want [new old]", got)
	}
	if _, err := DeleteVector("t", "new"); err != nil {
		t.Fatal(err)
	}
	if got := ids(SearchTopK([]float32{1, 0}, 5, "t")); len(got) != 1 || got[0] != "old" {
		t.Fatalf("got %v, want [old]", got)
	}
}
