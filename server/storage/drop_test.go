package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

func TestDroppedTableStaysGone(t *testing.T) {
	dir := setupTempStorage(t)
	if err := os.WriteFile(filepath.Join(dir, "old.json"), []byte(`{"x":{"id":"x","values":[1,2]}}`), 0644); err != nil {
		t.Fatal(err)
	}
	reload(t)
	put(t, "new", vec("a", 1, 2))
	put(t, "kept", vec("a", 1, 2))

	for _, name := range []string{"old", "new"} {
		dropped := false
		if err := Drop(name, func() { dropped = true }); err != nil || !dropped {
			t.Fatalf("drop %s: %v, callback called: %v", name, err, dropped)
		}
		if err := Drop(name, nil); !errors.Is(err, ErrTableNotFound) {
			t.Fatalf("second drop: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "old.json.dropped")); err != nil {
		t.Fatal("the imported file was not kept aside:", err)
	}
	reload(t)
	if got := Tables(); !reflect.DeepEqual(got, []TableInfo{{Name: "kept", Vectors: 1, Dimension: 2}}) {
		t.Fatalf("after restart: %+v", got)
	}

	put(t, "new", vec("b", 1, 2, 3)) // the name is free for another size
	reload(t)
	if got := contents(t, "new"); len(got) != 1 || len(got["b"].Values) != 3 {
		t.Fatalf("got %+v", got)
	}
}

// A crash after the folder was renamed must not bring the table back.
func TestInterruptedDropIsFinishedAtStart(t *testing.T) {
	setupTempStorage(t)
	put(t, "t", vec("a", 1))
	ResetForTest()
	if err := os.Rename(tableDir("t"), tableDir("t")+droppingSuffix); err != nil {
		t.Fatal(err)
	}
	reload(t)
	if got := Tables(); len(got) != 0 {
		t.Fatalf("table came back: %+v", got)
	}
	if _, err := os.Stat(tableDir("t") + droppingSuffix); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("leftover folder: %v", err)
	}
}

func TestFailedDropKeepsTheTable(t *testing.T) {
	setupTempStorage(t)
	put(t, "t", vec("a", 1))
	parent := filepath.Dir(tableDir("t"))
	if err := os.Chmod(parent, 0555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(parent, 0755)
	if err := Drop("t", func() { t.Error("callback called") }); err == nil {
		t.Skip("running as a user that ignores permissions")
	}
	put(t, "t", vec("b", 1))
	if len(contents(t, "t")) != 2 {
		t.Fatal("table is not usable after a failed drop")
	}
}

// Every write must land either in the table that is dropped or in a new one, and
// what the last table holds must also be on disk.
func TestWritesRacingWithDrops(t *testing.T) {
	setupTempStorage(t)
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				id := fmt.Sprintf("%d-%d", g, i)
				if err := InsertVector("t", models.Vector{ID: id, Values: []float32{1}}); err != nil {
					t.Error(err)
				}
				if i%10 == 9 {
					if err := Drop("t", nil); err != nil && !errors.Is(err, ErrTableNotFound) {
						t.Error(err)
					}
				}
				if _, err := DeleteVector("t", id); err != nil {
					t.Error(err)
				}
			}
			if err := InsertVector("last", models.Vector{ID: fmt.Sprint(g), Values: []float32{1}}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	put(t, "t", vec("end", 1))
	want := contents(t, "t")
	reload(t)
	if got := contents(t, "t"); !reflect.DeepEqual(got, want) {
		t.Fatalf("disk holds %d vectors, memory %d", len(got), len(want))
	}
	if len(contents(t, "last")) != 6 {
		t.Fatal("writes to another table were lost")
	}
}
