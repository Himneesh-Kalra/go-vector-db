package search

import (
	"sort"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
	"github.com/Himneesh-Kalra/go-vector-db/server/utils"
)

type BruteSearch struct{}

func (b BruteSearch) TopK(query []float32, k int, tableName string, table map[string]models.Vector) []Result {
	if k <= 0 || len(query) == 0 || len(table) == 0 {
		return []Result{}
	}

	results := make([]Result, 0, len(table))
	for id, vec := range table {
		if len(vec.Values) != len(query) {
			continue
		}
		score := utils.CosineSimilarity(query, vec.Values)
		results = append(results, Result{ID: id, Score: score, Values: vec.Values})
	}
	sort.Slice(results, func(i int, j int) bool {
		return results[i].Score > results[j].Score
	})
	if len(results) < k {
		return results
	}
	return results[:k]
}

// TopKAmong is TopK among the vectors with the given IDs.
func (b BruteSearch) TopKAmong(query []float32, k int, tableName string, table map[string]models.Vector, ids []string) []Result {
	chosen := make(map[string]models.Vector, len(ids))
	for _, id := range ids {
		if vec, ok := table[id]; ok {
			chosen[id] = vec
		}
	}
	return b.TopK(query, k, tableName, chosen)
}
