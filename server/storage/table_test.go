package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

func put(t *testing.T, table string, vecs ...models.Vector) {
	t.Helper()
	if err := PutBatch(table, vecs, nil); err != nil {
		t.Fatal(err)
	}
}

func contents(t *testing.T, table string) map[string]models.Vector {
	t.Helper()
	got, ok := GetTable(table)
	if !ok {
		t.Fatalf("table %q not found", table)
	}
	return got
}

func reload(t *testing.T) {
	t.Helper()
	if err := LoadAll(); err != nil {
		t.Fatal(err)
	}
}

func TestDataSurvivesRestart(t *testing.T) {
	setupTempStorage(t)
	put(t, "t", models.Vector{ID: "a", Values: []float32{1, 2}, Meta: map[string]string{"text": "hi"}}, vec("b", 3, 4))
	put(t, "t", vec("b", 5, 6), vec("c", 7, 8))
	if _, err := DeleteVector("t", "c"); err != nil {
		t.Fatal(err)
	}
	put(t, "emptied", vec("x", 1))
	if _, err := DeleteVector("emptied", "x"); err != nil {
		t.Fatal(err)
	}

	want := contents(t, "t")
	if len(want) != 2 || want["b"].Values[0] != 5 {
		t.Fatalf("unexpected contents %+v", want)
	}
	reload(t)
	if got := contents(t, "t"); !reflect.DeepEqual(got, want) {
		t.Fatalf("after restart got %+v, want %+v", got, want)
	}
	if got := contents(t, "emptied"); len(got) != 0 {
		t.Fatalf("emptied table has %+v", got)
	}
}

func TestBatchWithWrongSizeStoresNothing(t *testing.T) {
	setupTempStorage(t)
	bad := []models.Vector{vec("b", 1, 2), vec("c", 1, 2, 3)}
	if err := PutBatch("new", bad, nil); !errors.Is(err, ErrDimensionMismatch) {
		t.Fatalf("got %v, want ErrDimensionMismatch", err)
	}
	if _, ok := GetTable("new"); ok {
		t.Fatal("a rejected batch created its table")
	}
	put(t, "t", vec("a", 1, 2))
	if err := PutBatch("t", bad, nil); !errors.Is(err, ErrDimensionMismatch) {
		t.Fatalf("got %v, want ErrDimensionMismatch", err)
	}
	reload(t)
	if got := contents(t, "t"); len(got) != 1 {
		t.Fatalf("got %+v, want only a", got)
	}
}

func TestSnapshotEmptiesTheLogAndKeepsTheData(t *testing.T) {
	dir := setupTempStorage(t)
	defer func(old int64) { snapshotMin = old }(snapshotMin)
	snapshotMin = 2000

	for i := 0; i < 300; i++ {
		put(t, "t", vec(fmt.Sprint(i%50), float32(i), 1))
	}
	if _, err := DeleteVector("t", "7"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "tables", "t", "snapshot"))
	if err != nil {
		t.Fatalf("no snapshot was written: %v", err)
	}
	wal, err := os.Stat(filepath.Join(dir, "tables", "t", "wal"))
	if err != nil {
		t.Fatal(err)
	}
	if wal.Size() > max(snapshotMin, info.Size())+100 {
		t.Fatalf("log was not emptied: %d bytes", wal.Size())
	}
	want := contents(t, "t")
	if len(want) != 49 {
		t.Fatalf("got %d vectors, want 49", len(want))
	}
	reload(t)
	if got := contents(t, "t"); !reflect.DeepEqual(got, want) {
		t.Fatal("contents changed after restart")
	}
}

// A crash can leave the new snapshot next to the log it already includes.
func TestOldLogOverNewSnapshot(t *testing.T) {
	dir := setupTempStorage(t)
	put(t, "t", vec("a", 1, 1), vec("b", 2, 2))
	put(t, "t", vec("a", 3, 3))
	if _, err := DeleteVector("t", "b"); err != nil {
		t.Fatal(err)
	}
	want := contents(t, "t")
	walPath := filepath.Join(dir, "tables", "t", "wal")
	oldLog, err := os.ReadFile(walPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := tables["t"].snapshot(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(walPath, oldLog, 0644); err != nil {
		t.Fatal(err)
	}
	reload(t)
	if got := contents(t, "t"); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestFailedWriteChangesNothing(t *testing.T) {
	setupTempStorage(t)
	put(t, "t", vec("a", 1))
	l := tables["t"].log
	l.f = &faultyFile{logFile: l.f, failWrite: true}
	applied := false
	if err := PutBatch("t", []models.Vector{vec("b", 1)}, func(_ map[string]models.Vector, _ []models.Vector) { applied = true }); err == nil {
		t.Fatal("insert succeeded")
	}
	if _, err := DeleteIDs("t", []string{"a"}, func([]string) { applied = true }); err == nil {
		t.Fatal("delete succeeded")
	}
	if got := contents(t, "t"); applied || len(got) != 1 {
		t.Fatalf("applied=%v contents=%+v", applied, got)
	}
}

// blockedFile holds Sync until release is closed.
type blockedFile struct {
	logFile
	syncing, release chan struct{}
}

func (f *blockedFile) Sync() error {
	close(f.syncing)
	<-f.release
	return f.logFile.Sync()
}

func TestSearchesDoNotWaitForTheDisk(t *testing.T) {
	setupTempStorage(t)
	put(t, "t", vec("a", 1))
	l := tables["t"].log
	real := l.f
	blocked := &blockedFile{real, make(chan struct{}), make(chan struct{})}
	l.f = blocked

	inserted := make(chan error, 1)
	go func() { inserted <- PutBatch("t", []models.Vector{vec("b", 2)}, nil) }()
	<-blocked.syncing

	viewed := make(chan int, 1)
	go func() {
		View("t", func(vectors map[string]models.Vector) { viewed <- len(vectors) })
	}()
	select {
	case n := <-viewed:
		if n != 1 {
			t.Errorf("an unconfirmed vector is visible: %d vectors", n)
		}
	case <-time.After(5 * time.Second):
		t.Error("search waited for the disk")
	}
	close(blocked.release)
	if err := <-inserted; err != nil {
		t.Fatal(err)
	}
	l.f = real
}
