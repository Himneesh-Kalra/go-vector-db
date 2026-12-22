package storage

import (
	"errors"
	"testing"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

func TestInsertRejectsDifferentDimension(t *testing.T) {
	setupTempStorage(t)
	if err := InsertVector("t", models.Vector{ID: "a", Values: []float32{1, 2}}); err != nil {
		t.Fatal(err)
	}
	err := InsertVector("t", models.Vector{ID: "b", Values: []float32{1, 2, 3}})
	if !errors.Is(err, ErrDimensionMismatch) {
		t.Fatalf("got %v, want ErrDimensionMismatch", err)
	}
	// The only vector in a table may be replaced with a new size.
	if err := InsertVector("t", models.Vector{ID: "a", Values: []float32{1, 2, 3}}); err != nil {
		t.Fatal(err)
	}
}
