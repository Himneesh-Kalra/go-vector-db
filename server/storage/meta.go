package storage

import (
	"errors"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

// maxIndexedValue is the longest metadata value, in bytes, that a metaIndex holds.
// Longer ones are mostly text, which nobody filters by.
const maxIndexedValue = 256

// ErrEmptyFilter is returned when deleting by a filter that has no conditions.
var ErrEmptyFilter = errors.New("filter is empty")

// metaIndex finds the IDs of the vectors that have a metadata key with a value.
type metaIndex map[string]map[string]map[string]struct{}

func (m metaIndex) add(vec models.Vector) {
	for key, value := range vec.Meta {
		if len(value) > maxIndexedValue {
			continue
		}
		values := m[key]
		if values == nil {
			values = make(map[string]map[string]struct{})
			m[key] = values
		}
		ids := values[value]
		if ids == nil {
			ids = make(map[string]struct{})
			values[value] = ids
		}
		ids[vec.ID] = struct{}{}
	}
}

func (m metaIndex) remove(vec models.Vector) {
	for key, value := range vec.Meta {
		ids := m[key][value]
		delete(ids, vec.ID)
		if len(ids) > 0 {
			continue
		}
		delete(m[key], value)
		if len(m[key]) == 0 {
			delete(m, key)
		}
	}
}

// match returns the IDs of the vectors that have every key of filter with exactly
// its value. The caller holds dataMu or writeMu.
func (t *table) match(filter map[string]string) []string {
	// Start from the condition with the fewest vectors, and check the others on each.
	var fewest map[string]struct{}
	indexed := false
	for key, value := range filter {
		if len(value) > maxIndexedValue {
			continue
		}
		ids := t.meta[key][value]
		if !indexed || len(ids) < len(fewest) {
			fewest, indexed = ids, true
		}
	}

	if !indexed {
		var out []string
		for id, vec := range t.vectors {
			if hasMeta(vec, filter) {
				out = append(out, id)
			}
		}
		return out
	}
	out := make([]string, 0, len(fewest))
	for id := range fewest {
		if len(filter) == 1 || hasMeta(t.vectors[id], filter) {
			out = append(out, id)
		}
	}
	return out
}

func hasMeta(vec models.Vector, filter map[string]string) bool {
	for key, want := range filter {
		if got, ok := vec.Meta[key]; !ok || got != want {
			return false
		}
	}
	return true
}
