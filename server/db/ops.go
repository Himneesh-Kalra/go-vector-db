package db

import (
	"errors"
	"fmt"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
	"github.com/Himneesh-Kalra/go-vector-db/server/search"
	"github.com/Himneesh-Kalra/go-vector-db/server/storage"
)

// MaxK is the largest number of results a search may ask for.
const MaxK = 1000

var errInput = errors.New("invalid input")

func inputError(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{errInput}, args...)...)
}

// IsInputError reports whether err is the caller's mistake, so that its text is
// meant for them.
func IsInputError(err error) bool {
	return errors.Is(err, errInput) ||
		errors.Is(err, storage.ErrInvalidTableName) ||
		errors.Is(err, storage.ErrDimensionMismatch) ||
		errors.Is(err, storage.ErrEmptyFilter)
}

// InsertVectors stores vecs and adds them to the active search index. Either all of
// them are stored or none are.
func InsertVectors(table string, vecs []models.Vector) error {
	seen := make(map[string]bool, len(vecs))
	for i, vec := range vecs {
		switch {
		case vec.ID == "":
			return inputError("vector %d has no id", i+1)
		case len(vec.Values) == 0:
			return inputError("vector %q has no values", vec.ID)
		case seen[vec.ID]:
			return inputError("vector %q appears twice", vec.ID)
		}
		seen[vec.ID] = true
	}
	return storage.PutBatch(table, vecs, func(vectors map[string]models.Vector, stored []models.Vector) {
		s := currentSearcher()
		if loader, ok := s.(search.Loader); ok && loader.Load(table, vectors) {
			return // a new table: everything in it is indexed now
		}
		if updater, ok := s.(search.IndexUpdater); ok {
			for _, vec := range stored {
				updater.Upsert(table, vec)
			}
		}
	})
}

// InsertVector stores one vector and adds it to the active search index.
func InsertVector(table string, vec models.Vector) error {
	return InsertVectors(table, []models.Vector{vec})
}

// unindex returns a function that takes deleted vectors out of the active index.
func unindex(table string) func(ids []string) {
	return func(ids []string) {
		if updater, ok := currentSearcher().(search.IndexUpdater); ok {
			for _, id := range ids {
				updater.Delete(table, id)
			}
		}
	}
}

// DeleteIDs deletes the vectors with the given IDs in one step and returns how many
// there were.
func DeleteIDs(table string, ids []string) (int, error) {
	return storage.DeleteIDs(table, ids, unindex(table))
}

// DeleteWhere deletes every vector whose metadata matches filter in one step and
// returns how many there were.
func DeleteWhere(table string, filter map[string]string) (int, error) {
	return storage.DeleteWhere(table, filter, unindex(table))
}

// DeleteVector deletes one vector and reports whether it existed.
func DeleteVector(table string, id string) (bool, error) {
	n, err := DeleteIDs(table, []string{id})
	if errors.Is(err, storage.ErrTableNotFound) {
		return false, nil
	}
	return n > 0, err
}

// DropTable deletes a whole table.
func DropTable(table string) error {
	return storage.Drop(table, func() {
		if updater, ok := currentSearcher().(search.IndexUpdater); ok {
			updater.ResetTable(table)
		}
	})
}

// Query is a search for the K vectors most similar to Values, among those whose
// metadata has every key of Filter with exactly its value.
type Query struct {
	Values        []float32
	K             int
	Filter        map[string]string
	IncludeValues bool
}

// Search returns the results of q, best first. Their Values and Meta are shared with
// storage and must not be modified.
func Search(table string, q Query) ([]search.Result, error) {
	if q.K <= 0 || q.K > MaxK {
		return nil, inputError("k must be between 1 and %d", MaxK)
	}
	if len(q.Values) == 0 {
		return nil, inputError("query is required")
	}
	if err := storage.CheckQuerySize(table, len(q.Values)); err != nil {
		return nil, err
	}
	var results []search.Result
	err := storage.ViewMatching(table, q.Filter, func(vectors map[string]models.Vector, ids []string) {
		s := currentSearcher()
		if len(q.Filter) == 0 {
			results = s.TopK(q.Values, q.K, table, vectors)
		} else if subset, ok := s.(search.SubsetSearcher); ok {
			results = subset.TopKAmong(q.Values, q.K, table, vectors, ids)
		} else {
			results = search.BruteSearch{}.TopKAmong(q.Values, q.K, table, vectors, ids)
		}
		for i := range results {
			results[i].Meta = vectors[results[i].ID].Meta
			if !q.IncludeValues {
				results[i].Values = nil
			}
		}
	})
	return results, err
}
