package db

import (
	"errors"

	"github.com/Himneesh-Kalra/go-vector-db/server/search"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
)

// SearchTopK is Search for tests that expect it to work, or the table to be missing.
func SearchTopK(query []float32, k int, table string) []search.Result {
	results, err := Search(table, Query{Values: query, K: k, IncludeValues: true})
	if err != nil && !errors.Is(err, storage.ErrTableNotFound) {
		panic(err)
	}
	return results
}
