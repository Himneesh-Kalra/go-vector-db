package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

// On a case-insensitive filesystem "Docs" and "docs" would share one file.
func TestTableNamesDifferingOnlyInCaseAreRejected(t *testing.T) {
	setupTempStorage(t)
	if err := InsertVector("Docs", models.Vector{ID: "1", Values: []float32{1, 0}}); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		err := InsertVector("docs", models.Vector{ID: "2", Values: []float32{0, 1}})
		if !errors.Is(err, ErrTableNameConflict) {
			t.Fatalf("got %v, want ErrTableNameConflict", err)
		}
	}
	check()
	if err := LoadAll(); err != nil { // still rejected after a restart
		t.Fatal(err)
	}
	check()
}

func TestDamagedTableFileIsNotOverwritten(t *testing.T) {
	dir := setupTempStorage(t)
	path := filepath.Join(dir, "docs.json")
	damaged := []byte(`{"keep":{"id":"keep","values":[1,0]} TRUNCATED`)
	if err := os.WriteFile(path, damaged, 0644); err != nil {
		t.Fatal(err)
	}
	if err := LoadAll(); err != nil {
		t.Fatal(err)
	}

	for _, table := range []string{"docs", "DOCS"} {
		if err := InsertVector(table, models.Vector{ID: "new", Values: []float32{1, 1}}); err == nil {
			t.Errorf("insert into %q succeeded", table)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(damaged) {
		t.Fatalf("damaged file was overwritten with %s", got)
	}
}
