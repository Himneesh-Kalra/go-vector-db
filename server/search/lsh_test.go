package search

import (
	"fmt"
	"sync"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

func createSampleVectors() map[string]models.Vector {
	return map[string]models.Vector{
		"v1": {ID: "v1", Values: []float32{1, 0, 0, 0}},
		"v2": {ID: "v2", Values: []float32{0, 1, 0, 0}},
		"v3": {ID: "v3", Values: []float32{0, 0, 1, 0}},
		"v4": {ID: "v4", Values: []float32{0, 0, 0, 1}},
	}
}

func TestNewLSHSearch(t *testing.T) {
	lsh := NewLSHSearch(5, 4, 4)

	if lsh.L != 5 || lsh.K != 4 || lsh.Dim != 4 {
		t.Errorf("Expected L=5, K=4, Dim=4 but got L=%d, K=%d, Dim=%d", lsh.L, lsh.K, lsh.Dim)
	}

	// Verify clamping / defaults for invalid config values.
	clamped := NewLSHSearch(0, 128, -5)
	if clamped.L != defaultLSHL {
		t.Errorf("Expected default L=%d, got %d", defaultLSHL, clamped.L)
	}
	if clamped.K != maxLSHK {
		t.Errorf("Expected clamped K=%d, got %d", maxLSHK, clamped.K)
	}
	if clamped.Dim != 0 {
		t.Errorf("Expected Dim=0, got %d", clamped.Dim)
	}
}

func TestIndexTable(t *testing.T) {
	lsh := NewLSHSearch(3, 4, 4)
	vectors := createSampleVectors()
	lsh.indexTable("test", vectors)

	lsh.mu.RLock()
	idx, ok := lsh.tables["test"]
	lsh.mu.RUnlock()

	if !ok {
		t.Fatal("Table index not created")
	}
	if idx.dim != 4 {
		t.Errorf("Expected dim=4, got %d", idx.dim)
	}
	if len(idx.planes) != 3 || len(idx.planes[0]) != 4 {
		t.Errorf("Plane dimensions incorrect")
	}
	if len(idx.idHashes) != len(vectors) {
		t.Errorf("Expected %d indexed vectors, got %d", len(vectors), len(idx.idHashes))
	}
}

func TestTopKReturnsExpectedResults(t *testing.T) {
	lsh := NewLSHSearch(5, 6, 4)
	vectors := createSampleVectors()
	lsh.indexTable("test", vectors)

	query := []float32{1, 0, 0, 0} // Closest to v1
	results := lsh.TopK(query, 2, "test", vectors)

	if len(results) == 0 {
		t.Fatal("No results returned")
	}
	if results[0].ID != "v1" {
		t.Errorf("Expected v1 to be top result, got %s", results[0].ID)
	}
}

func TestTopKIncrementalUpsertAndDelete(t *testing.T) {
	lsh := NewLSHSearch(8, 6, 4)
	vectors := map[string]models.Vector{
		"v1": {ID: "v1", Values: []float32{1, 0, 0, 0}},
	}

	// Prime index with initial table.
	_ = lsh.TopK([]float32{1, 0, 0, 0}, 1, "inc", vectors)

	// Insert a brand-new vector aligned with [0, 1, 0, 0].
	newVec := models.Vector{ID: "v2", Values: []float32{0, 1, 0, 0}}
	vectors["v2"] = newVec
	lsh.Upsert("inc", newVec)

	res := lsh.TopK([]float32{0, 1, 0, 0}, 1, "inc", vectors)
	if len(res) != 1 || res[0].ID != "v2" {
		t.Fatalf("Expected v2 after incremental Upsert, got %+v", res)
	}

	// Delete v2 and confirm it's removed from both buckets and idHashes.
	delete(vectors, "v2")
	lsh.Delete("inc", "v2")

	lsh.mu.RLock()
	_, stillHasHash := lsh.tables["inc"].idHashes["v2"]
	lsh.mu.RUnlock()
	if stillHasHash {
		t.Fatal("Expected v2 to be removed from idHashes after Delete")
	}
}

func TestTopKMultiTableDifferentDimensions(t *testing.T) {
	lsh := NewLSHSearch(5, 6, 0)
	t2 := map[string]models.Vector{
		"a": {ID: "a", Values: []float32{1, 0}},
		"b": {ID: "b", Values: []float32{0, 1}},
	}
	t4 := createSampleVectors()

	r2 := lsh.TopK([]float32{1, 0}, 1, "dim2", t2)
	r4 := lsh.TopK([]float32{0, 0, 1, 0}, 1, "dim4", t4)

	if len(r2) != 1 || r2[0].ID != "a" {
		t.Fatalf("Expected 'a' from dim2 table, got %+v", r2)
	}
	if len(r4) != 1 || r4[0].ID != "v3" {
		t.Fatalf("Expected 'v3' from dim4 table, got %+v", r4)
	}

	// Re-query dim2 to ensure dim4 did not corrupt dim2's planes/buckets.
	r2Again := lsh.TopK([]float32{0, 1}, 1, "dim2", t2)
	if len(r2Again) != 1 || r2Again[0].ID != "b" {
		t.Fatalf("Expected 'b' from dim2 table after querying dim4, got %+v", r2Again)
	}
}

func TestTopKInvalidK(t *testing.T) {
	vectors := createSampleVectors()
	brute := BruteSearch{}
	lsh := NewLSHSearch(5, 6, 4)

	if res := brute.TopK([]float32{1, 0, 0, 0}, 0, "t", vectors); len(res) != 0 {
		t.Errorf("Expected empty result for brute k=0, got %d", len(res))
	}
	if res := brute.TopK([]float32{1, 0, 0, 0}, -3, "t", vectors); len(res) != 0 {
		t.Errorf("Expected empty result for brute k=-3, got %d", len(res))
	}
	if res := lsh.TopK([]float32{1, 0, 0, 0}, 0, "t", vectors); len(res) != 0 {
		t.Errorf("Expected empty result for lsh k=0, got %d", len(res))
	}
	if res := lsh.TopK([]float32{1, 0, 0, 0}, -2, "t", vectors); len(res) != 0 {
		t.Errorf("Expected empty result for lsh k=-2, got %d", len(res))
	}
}

func TestTopKFallbackBruteForce(t *testing.T) {
	// High K with 1 table forces a bucket miss so brute-force fallback triggers.
	lsh := NewLSHSearch(1, 64, 4)
	vectors := createSampleVectors()
	query := []float32{1, 0, 0, 0}

	results := lsh.TopK(query, 1, "test_brute", vectors)
	if len(results) == 0 {
		t.Fatal("No results returned by brute force fallback")
	}
	if results[0].ID != "v1" {
		t.Errorf("Expected v1 from brute search, got %s", results[0].ID)
	}
}

func TestLSHConcurrentAccess(t *testing.T) {
	lsh := NewLSHSearch(6, 8, 4)
	base := createSampleVectors()
	lsh.indexTable("conc", base)

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				id := fmt.Sprintf("g%d_v%d", gid, i)
				vec := models.Vector{ID: id, Values: []float32{float32(gid + 1), float32(i + 1), 0.5, 0.25}}
				lsh.Upsert("conc", vec)
				_ = lsh.TopK([]float32{1, 0.5, 0.25, 0}, 3, "conc", base)
				lsh.Delete("conc", id)
			}
		}(g)
	}
	wg.Wait()
}
