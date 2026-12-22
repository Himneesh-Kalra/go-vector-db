package search

import "github.com/Himneesh-Kalra/go-vector-db/server/models"

// Result is one stored vector and its similarity to the query. Values and Meta are
// shared with storage and must not be modified.
type Result struct {
	ID     string            `json:"id"`
	Score  float32           `json:"score"`
	Values []float32         `json:"values,omitempty"`
	Meta   map[string]string `json:"meta,omitempty"`
}

// VectorSearch defines the interface for Top-K vector similarity search.
type VectorSearch interface {
	TopK(query []float32, k int, tableName string, table map[string]models.Vector) []Result
}

// SubsetSearcher is an optional interface of searchers that can compare a query
// with chosen vectors of a table only. IDs that are not in the table are ignored.
type SubsetSearcher interface {
	VectorSearch
	TopKAmong(query []float32, k int, tableName string, table map[string]models.Vector, ids []string) []Result
}

// Loader is an optional interface of searchers that index a whole table at once.
type Loader interface {
	VectorSearch
	// Load indexes a table and reports true, or does nothing if that was done before.
	Load(tableName string, vectors map[string]models.Vector) bool
}

// IndexUpdater is an optional interface implemented by indexed searchers
// that need incremental updates when vectors are inserted or deleted.
type IndexUpdater interface {
	Upsert(tableName string, vec models.Vector)
	Delete(tableName string, id string)
	ResetTable(tableName string)
}
