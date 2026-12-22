package search

import "github.com/Himneesh-Kalra/go-vector-db/server/models"

type Result struct {
	ID     string
	Score  float32
	Values []float32
}

// VectorSearch defines the interface for Top-K vector similarity search.
type VectorSearch interface {
	TopK(query []float32, k int, tableName string, table map[string]models.Vector) []Result
}

// IndexUpdater is an optional interface implemented by indexed searchers
// that need incremental updates when vectors are inserted or deleted.
type IndexUpdater interface {
	Upsert(tableName string, vec models.Vector)
	Delete(tableName string, id string)
	ResetTable(tableName string)
}
