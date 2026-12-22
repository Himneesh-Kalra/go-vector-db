package search

import (
	"fmt"
	"math"
	"math/rand"
	"sync"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

func randomTable(r *rand.Rand, n, dim int) map[string]models.Vector {
	table := make(map[string]models.Vector, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprint(i)
		table[id] = models.Vector{ID: id, Values: randomValues(r, dim)}
	}
	return table
}

func randomValues(r *rand.Rand, dim int) []float32 {
	v := make([]float32, dim)
	for i := range v {
		v[i] = float32(r.NormFloat64())
	}
	return v
}

// sameAsBrute fails unless exact returns what brute force returns.
func sameAsBrute(t *testing.T, s *ExactSearch, table map[string]models.Vector, query []float32, k int) {
	t.Helper()
	want := BruteSearch{}.TopK(query, k, "t", table)
	got := s.TopK(query, k, "t", table)
	if len(got) != len(want) {
		t.Fatalf("n=%d k=%d: got %d results, want %d", len(table), k, len(got), len(want))
	}
	// Rounding differs, so vectors with all but equal scores may swap places. Every
	// result must still have the score brute force gives it and belong at its rank.
	scores := make(map[string]float32, len(table))
	for _, r := range (BruteSearch{}).TopK(query, len(table), "t", table) {
		scores[r.ID] = r.Score
	}
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) <= 1e-5 }
	seen := make(map[string]bool, len(got))
	for i, r := range got {
		score, ok := scores[r.ID]
		if !ok || seen[r.ID] || !near(r.Score, score) || !near(r.Score, want[i].Score) {
			t.Fatalf("n=%d k=%d result %d: got %s %v, want %s %v", len(table), k, i, r.ID, r.Score, want[i].ID, want[i].Score)
		}
		seen[r.ID] = true
		if &r.Values[0] != &table[r.ID].Values[0] {
			t.Fatalf("result %d does not carry the stored values", i)
		}
	}
}

func TestExactMatchesBrute(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	// 20000 is large enough to be scanned on several cores.
	for _, n := range []int{1, 7, 5000, 20000} {
		table := randomTable(r, n, 37)
		s := NewExactSearch()
		for _, k := range []int{1, 10, 100, n + 5, math.MaxInt} {
			sameAsBrute(t, s, table, randomValues(r, 37), k)
		}
	}
}

func TestExactSeesChanges(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	table := randomTable(r, 9000, 8)
	s := NewExactSearch()
	s.Load("t", table)
	for i := 0; i < 3000; i++ {
		id := fmt.Sprint(r.Intn(12000))
		if r.Intn(3) == 0 {
			delete(table, id)
			s.Delete("t", id)
		} else {
			vec := models.Vector{ID: id, Values: randomValues(r, 8)}
			table[id] = vec
			s.Upsert("t", vec)
		}
		if i%500 == 0 {
			sameAsBrute(t, s, table, randomValues(r, 8), 20)
		}
	}
	sameAsBrute(t, s, table, randomValues(r, 8), len(table))
}

func TestExactReusesSlots(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	table := randomTable(r, 100, 4)
	s := NewExactSearch()
	s.Load("t", table)
	for i := 0; i < 1000; i++ {
		s.Delete("t", "5")
		s.Upsert("t", table["5"])
		s.Upsert("t", table["6"])
	}
	if got := len(s.block("t").ids); got != 100 {
		t.Fatalf("block has %d slots for 100 vectors", got)
	}
}

func TestExactSizeChanges(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	s := NewExactSearch()

	// Imported tables can hold several sizes.
	table := randomTable(r, 10, 4)
	table["odd"] = models.Vector{ID: "odd", Values: []float32{1, 2}}
	sameAsBrute(t, s, table, randomValues(r, 4), 20)
	sameAsBrute(t, s, table, []float32{1, 1}, 20)
	sameAsBrute(t, s, table, []float32{1, 1, 1}, 20)

	// A table refilled with vectors of another size.
	for id := range table {
		delete(table, id)
		s.Delete("t", id)
	}
	for id, vec := range randomTable(r, 10, 6) {
		table[id] = vec
		s.Upsert("t", vec)
	}
	sameAsBrute(t, s, table, randomValues(r, 6), 3)

	// The only vector replaced with one of another size.
	table = map[string]models.Vector{"a": {ID: "a", Values: []float32{1, 0}}}
	s = NewExactSearch()
	sameAsBrute(t, s, table, []float32{1, 0}, 1)
	table["a"] = models.Vector{ID: "a", Values: []float32{0, 1, 0}}
	s.Upsert("t", table["a"])
	sameAsBrute(t, s, table, []float32{0, 1, 0}, 1)
}

func TestExactZeroVector(t *testing.T) {
	table := map[string]models.Vector{"z": {ID: "z", Values: []float32{0, 0}}}
	got := NewExactSearch().TopK([]float32{1, 0}, 1, "t", table)
	if len(got) != 1 || got[0].Score != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestExactConcurrentFirstSearches(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	table := randomTable(r, 9000, 8)
	query := randomValues(r, 8)
	s := NewExactSearch()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if got := s.TopK(query, 5, name, table); len(got) != 5 {
				t.Errorf("got %d results", len(got))
			}
		}(fmt.Sprint(i % 2))
	}
	wg.Wait()
}

func BenchmarkExact100k(b *testing.B) {
	r := rand.New(rand.NewSource(6))
	table := randomTable(r, 100_000, 768)
	query := randomValues(r, 768)
	exact := NewExactSearch()
	exact.Load("t", table)
	for name, s := range map[string]VectorSearch{"exact": exact, "brute": BruteSearch{}} {
		b.Run(name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				s.TopK(query, 10, "t", table)
			}
		})
	}
}
