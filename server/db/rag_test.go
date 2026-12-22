package db

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
	"github.com/Himneesh-Kalra/go-vector-db/server/search"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
)

func randomVector(r *rand.Rand, dim int) []float32 {
	v := make([]float32, dim)
	for i := range v {
		v[i] = float32(r.NormFloat64())
	}
	return v
}

// Filtered results must equal brute force over the matching vectors with every
// searcher, after updates, deletes and a restart.
func TestFilteredSearchMatchesBruteForce(t *testing.T) {
	const dim = 8
	hnsw := search.NewHNSWSearch(search.HNSWOptions{MinVectors: 200})
	defer hnsw.Close()
	defer UseExact()
	for name, searcher := range map[string]search.VectorSearch{
		"exact": search.NewExactSearch(), "hnsw": hnsw, "lsh": search.NewLSHSearch(2, 3, 0),
	} {
		t.Run(name, func(t *testing.T) {
			setupDB(t)
			Searcher = searcher
			r := rand.New(rand.NewSource(5))
			want := make(map[string]models.Vector)
			for step := 0; step < 120; step++ {
				switch {
				case step == 80:
					if err := storage.LoadAll(); err != nil {
						t.Fatal(err)
					}
				case step%10 == 9:
					source := fmt.Sprint(r.Intn(6))
					if _, err := DeleteWhere("t", map[string]string{"source": source}); err != nil {
						t.Fatal(err)
					}
					for id, v := range want {
						if v.Meta["source"] == source {
							delete(want, id)
						}
					}
				default:
					batch := make([]models.Vector, 0, 20)
					for _, i := range r.Perm(900)[:20] {
						v := models.Vector{ID: fmt.Sprint(i), Values: randomVector(r, dim),
							Meta: map[string]string{"source": fmt.Sprint(r.Intn(6)), "user": fmt.Sprint(r.Intn(2))}}
						batch = append(batch, v)
						want[v.ID] = v
					}
					if err := InsertVectors("t", batch); err != nil {
						t.Fatal(err)
					}
				}
				for _, filter := range []map[string]string{{"source": "1"}, {"source": "2", "user": "1"}, {"source": "none"}} {
					chosen := make(map[string]models.Vector)
					for id, v := range want {
						if v.Meta["source"] == filter["source"] && (filter["user"] == "" || v.Meta["user"] == filter["user"]) {
							chosen[id] = v
						}
					}
					query := randomVector(r, dim)
					expect := search.BruteSearch{}.TopK(query, 5, "t", chosen)
					got, err := Search("t", Query{Values: query, K: 5, Filter: filter})
					if err != nil || len(got) != len(expect) {
						t.Fatalf("step %d, %v: %d results, %v; want %d", step, filter, len(got), err, len(expect))
					}
					for i := range got {
						if d := got[i].Score - expect[i].Score; d > 1e-5 || d < -1e-5 {
							t.Fatalf("step %d, %v, rank %d: score %v, want %v", step, filter, i, got[i].Score, expect[i].Score)
						}
						if got[i].Meta["source"] != filter["source"] || got[i].Values != nil {
							t.Fatalf("step %d: wrong result %+v", step, got[i])
						}
					}
				}
			}
		})
	}
}

func TestInputChecks(t *testing.T) {
	setupDB(t)
	ok := models.Vector{ID: "a", Values: []float32{1, 2}}
	if err := InsertVectors("t", []models.Vector{ok}); err != nil {
		t.Fatal(err)
	}
	for want, batch := range map[string][]models.Vector{
		"vector 2 has no id":    {ok, {Values: []float32{1, 2}}},
		`"b" has no values`:     {ok, {ID: "b"}},
		`"a" appears twice`:     {ok, ok},
		`vector "c" has size 3`: {ok, {ID: "c", Values: []float32{1, 2, 3}}},
	} {
		if err := InsertVectors("t", batch); err == nil || !IsInputError(err) || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want an input error with %q", err, want)
		}
	}
	for want, q := range map[string]Query{
		"k must":           {Values: []float32{1, 2}},
		"k must be":        {Values: []float32{1, 2}, K: MaxK + 1},
		"query is":         {K: 1},
		"query has size 3": {Values: []float32{1, 2, 3}, K: 1},
	} {
		if _, err := Search("t", q); err == nil || !IsInputError(err) || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want an input error with %q", err, want)
		}
	}
	if _, err := Search("missing", Query{Values: []float32{1}, K: 1}); !errors.Is(err, storage.ErrTableNotFound) {
		t.Errorf("missing table: %v", err)
	}
}

// Searches that began before a drop must not leave old vectors in the index of the
// table that takes over the name.
func TestDropsRacingWithSearchesAndWrites(t *testing.T) {
	for name, use := range map[string]func() func(){
		"exact": func() func() { UseExact(); return func() {} },
		"hnsw": func() func() {
			h := search.NewHNSWSearch(search.HNSWOptions{MinVectors: 30})
			Searcher = h
			return h.Close
		},
		"lsh": func() func() { UseLSH(0); return func() {} },
	} {
		t.Run(name, func(t *testing.T) {
			setupDB(t)
			stop := use()
			defer UseExact()
			defer stop()
			done := make(chan struct{})
			var wg sync.WaitGroup
			for g := 0; g < 4; g++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					r := rand.New(rand.NewSource(int64(g)))
					for {
						select {
						case <-done:
							return
						default:
						}
						q := Query{Values: randomVector(r, 4), K: 5}
						if g%2 == 0 {
							q.Filter = map[string]string{"round": "x"}
						}
						if _, err := Search("t", q); err != nil && !errors.Is(err, storage.ErrTableNotFound) && !errors.Is(err, storage.ErrDimensionMismatch) {
							t.Error(err)
							return
						}
					}
				}()
			}
			r := rand.New(rand.NewSource(9))
			for round := 0; round < 60; round++ {
				dim := 4 + round%2
				batch := make([]models.Vector, 50)
				for i := range batch {
					batch[i] = models.Vector{ID: fmt.Sprintf("%d-%d", round, i), Values: randomVector(r, dim), Meta: map[string]string{"round": "x"}}
				}
				if err := InsertVectors("t", batch); err != nil {
					t.Fatal(err)
				}
				for _, filter := range []map[string]string{nil, {"round": "x"}} {
					got, err := Search("t", Query{Values: randomVector(r, dim), K: 50, Filter: filter})
					if err != nil || len(got) != 50 {
						t.Fatalf("round %d: %d results, %v", round, len(got), err)
					}
					for _, res := range got {
						if !strings.HasPrefix(res.ID, fmt.Sprint(round, "-")) || res.Meta == nil {
							t.Fatalf("round %d: %s is from a dropped table", round, res.ID)
						}
					}
				}
				if err := DropTable("t"); err != nil {
					t.Fatal(err)
				}
			}
			close(done)
			wg.Wait()
		})
	}
}

// A table made after the start must be indexed as it fills, not by its first search.
func TestNewTablesAreIndexedByInserts(t *testing.T) {
	setupDB(t)
	h := search.NewHNSWSearch(search.HNSWOptions{MinVectors: 100})
	h.Close() // nothing gets linked, so everything indexed keeps waiting
	Searcher = h
	defer UseExact()
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 3; i++ {
		batch := make([]models.Vector, 100)
		for j := range batch {
			batch[j] = models.Vector{ID: fmt.Sprint(i, "-", j), Values: randomVector(r, 4)}
		}
		if err := InsertVectors("t", batch); err != nil {
			t.Fatal(err)
		}
		if got := h.Waiting("t"); got != 100*(i+1) {
			t.Fatalf("after %d inserts the index knows %d vectors", 100*(i+1), got)
		}
	}
}
