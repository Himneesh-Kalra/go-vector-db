package search

import (
	"fmt"
	"math"
	"math/rand"
	"runtime"
	"testing"
	"time"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

// topicTable imitates text embeddings: vectors gather around topics and vary in
// fewer directions than they have dimensions.
func topicTable(r *rand.Rand, n, dim int) (table map[string]models.Vector, next func() []float32) {
	const latent, topics = 16, 30
	basis := make([][]float32, latent)
	for i := range basis {
		basis[i] = randomValues(r, dim)
	}
	centers := make([][]float32, topics)
	for i := range centers {
		centers[i] = randomValues(r, latent)
	}
	next = func() []float32 {
		c := centers[r.Intn(topics)]
		v := make([]float32, dim)
		for i, b := range basis {
			w := c[i] + 0.6*float32(r.NormFloat64())
			for d := range v {
				v[d] += w * b[d]
			}
		}
		return v
	}
	table = make(map[string]models.Vector, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprint(i)
		table[id] = models.Vector{ID: id, Values: next()}
	}
	return table, next
}

func newTestHNSW(t *testing.T) *HNSWSearch {
	s := NewHNSWSearch(HNSWOptions{MinVectors: 500})
	t.Cleanup(s.Close)
	return s
}

func waitBuilt(t *testing.T, s *HNSWSearch) {
	t.Helper()
	for deadline := time.Now().Add(60 * time.Second); s.Waiting("t") > 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("graph not finished, %d vectors waiting", s.Waiting("t"))
		}
	}
}

func recall(t *testing.T, s VectorSearch, table map[string]models.Vector, next func() []float32, k int) float64 {
	t.Helper()
	const queries = 50
	hits := 0
	for i := 0; i < queries; i++ {
		q := next()
		want := make(map[string]bool)
		for _, r := range (BruteSearch{}).TopK(q, k, "t", table) {
			want[r.ID] = true
		}
		got := s.TopK(q, k, "t", table)
		if len(got) != min(k, len(table)) {
			t.Fatalf("got %d results, want %d", len(got), min(k, len(table)))
		}
		seen := make(map[string]bool)
		for j, r := range got {
			vec, ok := table[r.ID]
			if !ok || seen[r.ID] {
				t.Fatalf("result %q is deleted, unknown or repeated", r.ID)
			}
			seen[r.ID] = true
			if &r.Values[0] != &vec.Values[0] {
				t.Fatalf("result %q does not carry the stored values", r.ID)
			}
			if j > 0 && r.Score > got[j-1].Score {
				t.Fatal("results are not in order")
			}
			if want[r.ID] {
				hits++
			}
		}
	}
	return float64(hits) / float64(queries*k)
}

func wantRecall(t *testing.T, s VectorSearch, table map[string]models.Vector, next func() []float32, k int, least float64) {
	t.Helper()
	if got := recall(t, s, table, next, k); got < least {
		t.Errorf("recall@%d is %.3f, want at least %.2f", k, got, least)
	}
}

func TestHNSWRecall(t *testing.T) {
	table, next := topicTable(rand.New(rand.NewSource(1)), 5000, 32)
	s := newTestHNSW(t)
	s.Load("t", table)
	waitBuilt(t, s)
	if g := s.table("t").graph; g == nil || g.linked != 5000 {
		t.Fatal("no complete graph was built")
	}
	for _, k := range []int{1, 10, 100} {
		wantRecall(t, s, table, next, k, 0.95)
	}
	if got := s.TopK(next(), math.MaxInt, "t", table); len(got) != 5000 {
		t.Fatalf("asked for everything, got %d", len(got))
	}
}

func TestHNSWSmallTableIsExact(t *testing.T) {
	table, next := topicTable(rand.New(rand.NewSource(2)), 499, 16)
	s := newTestHNSW(t)
	s.Load("t", table)
	if s.table("t").graph != nil {
		t.Fatal("a small table got a graph")
	}
	wantRecall(t, s, table, next, 10, 1)

	vec := models.Vector{ID: "one more", Values: next()}
	table[vec.ID] = vec
	s.Upsert("t", vec)
	if s.table("t").graph == nil {
		t.Fatal("the table grew but got no graph")
	}
	waitBuilt(t, s)
	wantRecall(t, s, table, next, 10, 0.95)
}

// Every change must show in the very next search, whatever the builder is doing.
func TestHNSWSeesChangesWhileBuilding(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	table, next := topicTable(r, 4000, 32)
	s := newTestHNSW(t)
	s.Load("t", table)
	building := 0
	for i := 0; i < 6000; i++ {
		id := fmt.Sprint(r.Intn(5000))
		old, existed := table[id]
		if existed && r.Intn(2) == 0 {
			delete(table, id)
			s.Delete("t", id)
		} else {
			vec := models.Vector{ID: id, Values: next()}
			table[id] = vec
			s.Upsert("t", vec)
			if i%10 == 0 {
				got := s.TopK(vec.Values, 1, "t", table)
				if len(got) != 1 || got[0].Score < 0.9999 {
					t.Fatalf("change %d: vector %s not found after insert: %+v", i, id, got)
				}
			}
		}
		if existed && i%10 == 0 {
			for _, r := range s.TopK(old.Values, 5, "t", table) {
				if _, ok := table[r.ID]; !ok {
					t.Fatalf("change %d: deleted vector %s returned", i, r.ID)
				}
				if r.ID == id && r.Score > 0.99999 {
					t.Fatalf("change %d: old value of %s returned", i, id)
				}
			}
		}
		if s.Waiting("t") > 0 {
			building++
		}
	}
	if building == 0 {
		t.Fatal("the builder was never busy, so this tested nothing")
	}
	waitBuilt(t, s)
	wantRecall(t, s, table, next, 10, 0.95)
}

func TestHNSWRebuildsAfterManyDeletes(t *testing.T) {
	table, next := topicTable(rand.New(rand.NewSource(4)), 5000, 32)
	s := newTestHNSW(t)
	s.Load("t", table)
	waitBuilt(t, s)
	first := s.table("t").graph
	for i := 0; i < 1500; i++ {
		id := fmt.Sprint(i)
		if i%2 == 0 {
			delete(table, id)
			s.Delete("t", id)
		} else {
			table[id] = models.Vector{ID: id, Values: next()}
			s.Upsert("t", table[id])
		}
	}
	waitBuilt(t, s)
	ht := s.table("t")
	if ht.graph == first {
		t.Fatal("the graph was not rebuilt")
	}
	wantRecall(t, s, table, next, 10, 0.95)

	// Slots of deleted vectors are used again.
	before := len(ht.block.ids)
	for i := 0; i < 500; i++ {
		vec := models.Vector{ID: fmt.Sprint("again", i), Values: next()}
		table[vec.ID] = vec
		s.Upsert("t", vec)
	}
	waitBuilt(t, s)
	if after := len(ht.block.ids); after != before {
		t.Fatalf("block grew from %d to %d slots with free ones left", before, after)
	}
	wantRecall(t, s, table, next, 10, 0.95)
}

func TestHNSWDuplicatesAndZeros(t *testing.T) {
	table := make(map[string]models.Vector)
	for i := 0; i < 1000; i++ {
		id := fmt.Sprint(i)
		table[id] = models.Vector{ID: id, Values: []float32{1, 1, 1}}
		if i%3 == 0 {
			table[id] = models.Vector{ID: id, Values: []float32{0, 0, 0}}
		}
	}
	table["only"] = models.Vector{ID: "only", Values: []float32{-1, 0, 0}}
	s := newTestHNSW(t)
	s.Load("t", table)
	waitBuilt(t, s)
	got := s.TopK([]float32{1, 1, 1}, 10, "t", table)
	if len(got) != 10 || got[9].Score < 0.9999 {
		t.Fatalf("got %+v", got)
	}
	got = s.TopK([]float32{-1, 0, 0}, 1, "t", table)
	if len(got) != 1 || got[0].ID != "only" {
		t.Errorf("a vector unlike 1000 identical ones is lost: %+v", got)
	}
}

// Repeated chunks, such as page footers, must not hide other vectors, and each copy
// is found and deleted on its own.
func TestHNSWRepeatedVectors(t *testing.T) {
	r := rand.New(rand.NewSource(8))
	table, next := topicTable(r, 3000, 32)
	footers := [][]float32{next(), next(), next()}
	for i := 0; i < 2000; i++ {
		id := fmt.Sprint("footer", i)
		table[id] = models.Vector{ID: id, Values: footers[i%3]}
	}
	s := newTestHNSW(t)
	s.Load("t", table)
	waitBuilt(t, s)

	copies := func(want int) {
		t.Helper()
		got := s.TopK(footers[0], 900, "t", table)
		n := 0
		for _, r := range got {
			if r.Score > 0.99999 {
				n++
			}
		}
		if n != want {
			t.Errorf("found %d copies, want %d", n, want)
		}
	}
	copies(667)
	for i := 0; i < 900; i += 3 { // the first copies, which hold the node
		delete(table, fmt.Sprint("footer", i))
		s.Delete("t", fmt.Sprint("footer", i))
	}
	copies(367)

	missed := 0
	for i := 0; i < 3000; i += 10 {
		vec := table[fmt.Sprint(i)]
		if got := s.TopK(vec.Values, 1, "t", table); len(got) != 1 || got[0].ID != vec.ID {
			missed++
		}
	}
	if missed > 3 {
		t.Errorf("%d of 300 other vectors not found by their own values", missed)
	}
}

func TestHNSWSizeChangesWhileBuilding(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	s := newTestHNSW(t)
	for round := 0; round < 5; round++ {
		dim := 8 + round
		table, next := topicTable(r, 1500, dim)
		for _, vec := range table {
			s.Upsert("t", vec)
		}
		s.TopK(next(), 1, "t", table) // starts the build
		if got := s.TopK(make([]float32, dim+1), 3, "t", table); len(got) != 0 {
			t.Fatalf("query of another size returned %d results", len(got))
		}
		wantRecall(t, s, table, next, 5, 0.95)
		for id := range table { // emptied while the builder may still be busy
			delete(table, id)
			s.Delete("t", id)
		}
		if got := s.TopK(next(), 1, "t", table); len(got) != 0 {
			t.Fatal("an emptied table returned results")
		}
	}
}

func TestHNSWShrinkingTableGoesBackToExact(t *testing.T) {
	table, next := topicTable(rand.New(rand.NewSource(6)), 1000, 16)
	s := newTestHNSW(t)
	s.Load("t", table)
	waitBuilt(t, s)
	for i := 0; i < 900; i++ {
		delete(table, fmt.Sprint(i))
		s.Delete("t", fmt.Sprint(i))
	}
	if s.table("t").graph != nil {
		t.Fatal("a table of 100 still has a graph")
	}
	wantRecall(t, s, table, next, 10, 1)
}

func TestHNSWCloseStopsTheBuilder(t *testing.T) {
	table, next := topicTable(rand.New(rand.NewSource(7)), 5000, 32)
	before := runtime.NumGoroutine()
	s := NewHNSWSearch(HNSWOptions{MinVectors: 500})
	s.Load("t", table)
	s.Close()
	s.Close()
	for i := 0; runtime.NumGoroutine() > before; i++ {
		if i > 200 {
			t.Fatalf("%d goroutines before, %d after", before, runtime.NumGoroutine())
		}
		time.Sleep(5 * time.Millisecond)
	}
	wantRecall(t, s, table, next, 10, 0.95) // searches still work
}
