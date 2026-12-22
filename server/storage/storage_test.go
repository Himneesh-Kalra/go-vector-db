package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

func setupTempStorage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	DataDir = dir
	ResetForTest()
	return dir
}

func TestValidateTableName(t *testing.T) {
	valid := []string{"table1", "my_table", "embeddings-v2", "A"}
	for _, name := range valid {
		if err := ValidateTableName(name); err != nil {
			t.Errorf("Expected %q to be valid, got %v", name, err)
		}
	}

	invalid := []string{"", "../evil", "a/b", "a\\b", ".hidden", "has space", "bad.json"}
	for _, name := range invalid {
		err := ValidateTableName(name)
		if !errors.Is(err, ErrInvalidTableName) {
			t.Errorf("Expected ErrInvalidTableName for %q, got %v", name, err)
		}
	}
}

func TestInsertDeleteAtomicAndNoReload(t *testing.T) {
	dir := setupTempStorage(t)

	// Write a separate table file directly on disk; SaveTable must NOT reload it.
	if err := os.WriteFile(filepath.Join(dir, "other.json"), []byte(`{"x":{"id":"x","values":[1,2]}}`), 0644); err != nil {
		t.Fatal(err)
	}

	vec := models.Vector{ID: "v1", Values: []float32{0.1, 0.2}, Meta: map[string]string{"k": "v"}}
	if err := InsertVector("tbl", vec); err != nil {
		t.Fatalf("InsertVector failed: %v", err)
	}

	if _, ok := GetTable("other"); ok {
		t.Fatal("SaveTable should not call LoadAll and pull unrelated tables from disk")
	}

	tbl, ok := GetTable("tbl")
	if !ok || len(tbl) != 1 {
		t.Fatalf("Expected 1 vector in tbl, got ok=%v len=%d", ok, len(tbl))
	}

	// Mutating returned clone must not mutate internal storage.
	tbl["v1"].Values[0] = 999
	tblFresh, _ := GetTable("tbl")
	if tblFresh["v1"].Values[0] == 999 {
		t.Fatal("GetTable returned aliased slice instead of clone")
	}

	deleted, err := DeleteVector("tbl", "v1")
	if err != nil || !deleted {
		t.Fatalf("Expected delete success, got deleted=%v err=%v", deleted, err)
	}
	tblAfter, _ := GetTable("tbl")
	if len(tblAfter) != 0 {
		t.Fatalf("Expected 0 vectors after delete, got %d", len(tblAfter))
	}
}

func TestInsertVectorRollbackOnSaveFailure(t *testing.T) {
	dir := setupTempStorage(t)
	// Point DataDir to a regular file so CreateTemp fails.
	filePath := filepath.Join(dir, "not_a_dir")
	if err := os.WriteFile(filePath, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	DataDir = filePath

	err := InsertVector("tbl", models.Vector{ID: "v1", Values: []float32{1, 2}})
	if err == nil {
		t.Fatal("Expected error when saving to invalid DataDir")
	}
	if _, ok := GetTable("tbl"); ok {
		t.Fatal("Expected in-memory table insert to be rolled back on save failure")
	}
}

func TestStorageConcurrentAccess(t *testing.T) {
	setupTempStorage(t)

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				id := fmt.Sprintf("g%d_v%d", gid, i)
				vec := models.Vector{ID: id, Values: []float32{float32(gid), float32(i)}}
				if err := InsertVector("shared", vec); err != nil {
					t.Errorf("InsertVector error: %v", err)
				}
				_, _ = GetTable("shared")
				if _, err := DeleteVector("shared", id); err != nil {
					t.Errorf("DeleteVector error: %v", err)
				}
			}
		}(g)
	}
	wg.Wait()
}
