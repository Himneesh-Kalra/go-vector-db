package storage

import (
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

func matching(t *testing.T, table string, filter map[string]string) []string {
	t.Helper()
	var got []string
	if err := ViewMatching(table, filter, func(_ map[string]models.Vector, ids []string) {
		got = append([]string{}, ids...)
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(got)
	return got
}

// Random inserts, updates, deletes and restarts, checked against a plain scan.
func TestFilterMatchesAPlainScan(t *testing.T) {
	setupTempStorage(t)
	r := rand.New(rand.NewSource(1))
	long := strings.Repeat("x", maxIndexedValue+1)
	randomMeta := func() map[string]string {
		meta := map[string]string{}
		if r.Intn(4) > 0 {
			meta["source"] = fmt.Sprint("doc", r.Intn(5))
		}
		if r.Intn(2) > 0 {
			meta["user"] = fmt.Sprint("u", r.Intn(3))
		}
		if r.Intn(3) == 0 {
			meta["text"] = long + fmt.Sprint(r.Intn(3))
		}
		if r.Intn(5) == 0 {
			meta["note"] = ""
		}
		return meta
	}
	filters := []map[string]string{
		{"source": "doc1"}, {"source": "doc1", "user": "u2"}, {"user": "u0"},
		{"text": long + "1"}, {"text": long + "1", "source": "doc3"},
		{"source": "missing"}, {"missing": "doc1"}, {"note": ""}, {"missing": ""}, {"text": ""},
	}
	want := make(map[string]map[string]string)
	put(t, "t", vec("first", 1))
	want["first"] = nil
	for step := 0; step < 300; step++ {
		switch r.Intn(10) {
		case 0:
			filter := filters[r.Intn(len(filters))]
			expect := 0
			for id, meta := range want {
				if matchesPlainly(meta, filter) {
					delete(want, id)
					expect++
				}
			}
			if n, err := DeleteWhere("t", filter, nil); err != nil || n != expect {
				t.Fatalf("step %d: deleted %d, %v; want %d", step, n, err, expect)
			}
		case 1, 2:
			id := fmt.Sprint(r.Intn(80))
			_, exists := want[id]
			delete(want, id)
			if n, err := DeleteIDs("t", []string{id, id, "nobody"}, nil); err != nil || (n == 1) != exists {
				t.Fatalf("step %d: deleted %d, %v; existed: %v", step, n, err, exists)
			}
		case 3:
			reload(t)
		default:
			var batch []models.Vector
			for i := 0; i < 5; i++ {
				v := models.Vector{ID: fmt.Sprint(r.Intn(80)), Values: []float32{1}, Meta: randomMeta()}
				batch = append(batch, v)
				want[v.ID] = v.Meta
			}
			put(t, "t", batch...)
		}
		for _, filter := range filters {
			expect := []string{}
			for id, meta := range want {
				if matchesPlainly(meta, filter) {
					expect = append(expect, id)
				}
			}
			sort.Strings(expect)
			if got := matching(t, "t", filter); !reflect.DeepEqual(append([]string{}, got...), expect) {
				t.Fatalf("step %d, filter %.40v: got %v, want %v", step, filter, got, expect)
			}
		}
	}

	// Nothing may stay behind once every vector is gone.
	var all []string
	for id := range want {
		all = append(all, id)
	}
	if _, err := DeleteIDs("t", all, nil); err != nil {
		t.Fatal(err)
	}
	if left := tables["t"].meta; len(left) != 0 {
		t.Fatalf("the index of an empty table holds %v", left)
	}
}

func matchesPlainly(meta, filter map[string]string) bool {
	for k, v := range filter {
		if got, ok := meta[k]; !ok || got != v {
			return false
		}
	}
	return true
}

func TestDeleteManySurvivesRestart(t *testing.T) {
	setupTempStorage(t)
	put(t, "t", vec("a", 1), vec("b/c d", 1), vec("e", 1))
	if n, err := DeleteIDs("t", []string{"a", "b/c d"}, nil); err != nil || n != 2 {
		t.Fatalf("deleted %d, %v", n, err)
	}
	reload(t)
	if got := contents(t, "t"); len(got) != 1 || got["e"].ID != "e" {
		t.Fatalf("got %+v, want only e", got)
	}
}

func TestDeleteManyFailsWhole(t *testing.T) {
	setupTempStorage(t)
	put(t, "t", vec("a", 1), vec("b", 1))
	l := tables["t"].log
	l.f = &faultyFile{logFile: l.f, failWrite: true}
	if _, err := DeleteIDs("t", []string{"a", "b"}, func([]string) { t.Error("applied") }); err == nil {
		t.Fatal("delete succeeded")
	}
	if got := contents(t, "t"); len(got) != 2 {
		t.Fatalf("got %+v, want both", got)
	}
}

func TestDeleteWithoutAFilterIsRefused(t *testing.T) {
	setupTempStorage(t)
	put(t, "t", vec("a", 1))
	for _, filter := range []map[string]string{nil, {}} {
		if _, err := DeleteWhere("t", filter, nil); err == nil {
			t.Fatal("an empty filter was accepted")
		}
	}
	if len(contents(t, "t")) != 1 {
		t.Fatal("vectors were deleted")
	}
}

func TestOperationsOnMissingAndDamagedTables(t *testing.T) {
	setupTempStorage(t)
	damaged["broken"] = errors.New("cut short")
	for table, want := range map[string]error{"missing": ErrTableNotFound, "broken": ErrTableDamaged, "../x": ErrInvalidTableName} {
		_, idsErr := DeleteIDs(table, []string{"a"}, nil)
		_, whereErr := DeleteWhere(table, map[string]string{"a": "b"}, nil)
		viewErr := ViewMatching(table, nil, func(map[string]models.Vector, []string) {})
		for _, err := range []error{idsErr, whereErr, viewErr, CheckQuerySize(table, 1), Drop(table, nil)} {
			if !errors.Is(err, want) {
				t.Errorf("%s: got %v, want %v", table, err, want)
			}
		}
	}
}

func TestCheckQuerySize(t *testing.T) {
	setupTempStorage(t)
	put(t, "t", vec("a", 1, 2))
	if err := CheckQuerySize("t", 2); err != nil {
		t.Fatal(err)
	}
	if err := CheckQuerySize("t", 3); !errors.Is(err, ErrDimensionMismatch) || !strings.Contains(err.Error(), "2") || !strings.Contains(err.Error(), "3") {
		t.Fatalf("got %v, want an error naming both sizes", err)
	}
	if _, err := DeleteVector("t", "a"); err != nil {
		t.Fatal(err)
	}
	if err := CheckQuerySize("t", 3); err != nil {
		t.Fatalf("an empty table takes any size, got %v", err)
	}
}
