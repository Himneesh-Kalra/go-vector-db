// Package storage keeps tables of vectors in memory and on disk. A write is
// appended to its table's log and synced before it is confirmed. When a log grows
// large, a snapshot of the table replaces it.
package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

var (
	// ErrInvalidTableName is returned when a table name contains disallowed characters.
	ErrInvalidTableName = errors.New("invalid table name")

	// ErrDimensionMismatch is returned when a vector's size differs from its table's.
	ErrDimensionMismatch = errors.New("vector dimension mismatch")

	// ErrTableNameConflict is returned when a new table's name differs from an existing one only in case.
	ErrTableNameConflict = errors.New("table name conflict")

	// ErrTableNotFound is returned when a table does not exist.
	ErrTableNotFound = errors.New("table not found")

	// ErrTableDamaged is returned when a table's files could not be loaded.
	ErrTableDamaged = errors.New("table is damaged")

	DataDir string

	mu     sync.RWMutex // guards tables and damaged, not the tables themselves
	tables = make(map[string]*table)

	// damaged holds tables whose files failed to load. They are left untouched,
	// so that whatever they still contain is not lost.
	damaged = make(map[string]error)

	tableNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)
)

// ValidateTableName checks that table is safe to use as a directory name under DataDir.
func ValidateTableName(table string) error {
	if !tableNamePattern.MatchString(table) {
		return fmt.Errorf("%w: %q (must match %s)", ErrInvalidTableName, table, tableNamePattern.String())
	}
	return nil
}

func notFound(name string) error { return fmt.Errorf("%w: %q", ErrTableNotFound, name) }

// find returns a table, or an error that says why it cannot be used.
func find(name string) (*table, error) {
	if err := ValidateTableName(name); err != nil {
		return nil, err
	}
	mu.RLock()
	defer mu.RUnlock()
	if t := tables[name]; t != nil {
		return t, nil
	}
	if err := damaged[name]; err != nil {
		return nil, fmt.Errorf("%w: %q could not be loaded: %v", ErrTableDamaged, name, err)
	}
	return nil, notFound(name)
}

func lookup(name string) *table {
	mu.RLock()
	defer mu.RUnlock()
	return tables[name]
}

// checkNewTableLocked reports whether a table may be created. The caller holds mu.
func checkNewTableLocked(name string) error {
	for other, err := range damaged {
		if strings.EqualFold(other, name) {
			return fmt.Errorf("%w: %q could not be loaded, fix or move its files and restart: %v", ErrTableDamaged, other, err)
		}
	}
	// Table directories must stay distinct on case-insensitive filesystems.
	for other := range tables {
		if other != name && strings.EqualFold(other, name) {
			return fmt.Errorf("%w: %q differs from existing table %q only in case", ErrTableNameConflict, name, other)
		}
	}
	return nil
}

// PutFunc gets a table's vectors and those just stored in it. It must not modify them.
type PutFunc func(vectors map[string]models.Vector, stored []models.Vector)

// PutBatch stores vecs in one step: after an error or a crash either all of them
// are stored or none are. It creates the table if needed. applied, if not nil, is
// called once they are stored, while searches are held off.
func PutBatch(name string, vecs []models.Vector, applied PutFunc) error {
	if err := ValidateTableName(name); err != nil {
		return err
	}
	if len(vecs) == 0 {
		return nil
	}
	for {
		// A table dropped while this waited for it is no longer there to be found.
		if err := putBatch(name, vecs, applied); err != errDropped {
			return err
		}
	}
}

func putBatch(name string, vecs []models.Vector, applied PutFunc) error {
	if t := lookup(name); t != nil {
		return t.put(vecs, applied)
	}

	// The first write to a table holds mu, so that nobody sees the table if it fails.
	mu.Lock()
	if t := tables[name]; t != nil {
		mu.Unlock()
		return t.put(vecs, applied)
	}
	defer mu.Unlock()
	if err := checkNewTableLocked(name); err != nil {
		return err
	}
	dir := tableDir(name)
	if err := makeTableDir(dir); err != nil {
		return fmt.Errorf("failed to create table %s: %w", name, err)
	}
	t, err := openTable(name, dir)
	if err == nil {
		if err = t.put(vecs, applied); err != nil {
			t.log.close()
		}
	}
	if err != nil {
		return errors.Join(err, os.RemoveAll(dir))
	}
	tables[name] = t
	return nil
}

func tableDir(name string) string { return filepath.Join(DataDir, tablesDirName, name) }

// makeTableDir creates dir, which must not exist yet.
func makeTableDir(dir string) error {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0755); err != nil {
		return err
	}
	return errors.Join(syncDir(parent), syncDir(filepath.Dir(parent)))
}

// InsertVector stores one vector, creating its table if needed.
func InsertVector(table string, vec models.Vector) error {
	return PutBatch(table, []models.Vector{vec}, nil)
}

// DeleteIDs removes the vectors with the given IDs in one step and returns how many
// existed. applied, if not nil, gets their IDs while searches are held off.
func DeleteIDs(name string, ids []string, applied func(ids []string)) (int, error) {
	t, err := find(name)
	if err != nil {
		return 0, err
	}
	return deleteFrom(t, func() []string { return ids }, applied)
}

// DeleteWhere is DeleteIDs for every vector whose metadata matches filter, which
// must not be empty.
func DeleteWhere(name string, filter map[string]string, applied func(ids []string)) (int, error) {
	if len(filter) == 0 {
		return 0, ErrEmptyFilter
	}
	t, err := find(name)
	if err != nil {
		return 0, err
	}
	return deleteFrom(t, func() []string { return t.match(filter) }, applied)
}

func deleteFrom(t *table, pick func() []string, applied func([]string)) (int, error) {
	n, err := t.delete(pick, applied)
	if err == errDropped {
		return 0, notFound(t.name)
	}
	return n, err
}

// DeleteVector removes a vector and reports whether it existed.
func DeleteVector(table, id string) (bool, error) {
	n, err := DeleteIDs(table, []string{id}, nil)
	if errors.Is(err, ErrTableNotFound) {
		return false, nil
	}
	return n > 0, err
}

// view calls fn while t cannot change.
func (t *table) view(fn func() error) error {
	t.dataMu.RLock()
	defer t.dataMu.RUnlock()
	if t.dropped {
		return notFound(t.name)
	}
	return fn()
}

// View calls fn with a table's vectors and reports whether the table exists. The
// map is only valid during the call. The vectors stay valid but are shared: fn
// must not modify them.
func View(name string, fn func(vectors map[string]models.Vector)) bool {
	return ViewMatching(name, nil, func(vectors map[string]models.Vector, _ []string) { fn(vectors) }) == nil
}

// ViewMatching is View with the IDs of the vectors whose metadata matches filter.
// With an empty filter it passes no IDs.
func ViewMatching(name string, filter map[string]string, fn func(vectors map[string]models.Vector, ids []string)) error {
	t, err := find(name)
	if err != nil {
		return err
	}
	return t.view(func() error {
		var ids []string
		if len(filter) > 0 {
			ids = t.match(filter)
		}
		fn(t.vectors, ids)
		return nil
	})
}

// CheckQuerySize reports an error if a table has vectors, but none of this size.
func CheckQuerySize(name string, size int) error {
	t, err := find(name)
	if err != nil {
		return err
	}
	return t.view(func() error {
		if dim := t.dim(nil); dim != 0 && t.dims[size] == 0 {
			return fmt.Errorf("%w: query has size %d, table %q holds vectors of size %d", ErrDimensionMismatch, size, name, dim)
		}
		return nil
	})
}

// TableInfo describes a table.
type TableInfo struct {
	Name      string `json:"name"`
	Vectors   int    `json:"vectors"`
	Dimension int    `json:"dimension"` // 0 if the table is empty
}

// Tables describes every loaded table, in order of name.
func Tables() []TableInfo {
	names := TableNames()
	sort.Strings(names)
	infos := make([]TableInfo, 0, len(names))
	for _, name := range names {
		if t := lookup(name); t != nil {
			t.view(func() error {
				infos = append(infos, TableInfo{Name: name, Vectors: len(t.vectors), Dimension: t.dim(nil)})
				return nil
			})
		}
	}
	return infos
}

// CopyTable returns a deep copy of a table.
func CopyTable(name string) (map[string]models.Vector, error) {
	var out map[string]models.Vector
	err := ViewMatching(name, nil, func(vectors map[string]models.Vector, _ []string) {
		out = make(map[string]models.Vector, len(vectors))
		for id, vec := range vectors {
			out[id] = cloneVector(vec)
		}
	})
	return out, err
}

// GetTable is CopyTable for callers that only care whether there is a table.
func GetTable(name string) (map[string]models.Vector, bool) {
	out, err := CopyTable(name)
	return out, err == nil
}

// cloneVector returns a deep copy of a single vector.
func cloneVector(vec models.Vector) models.Vector {
	valuesCopy := make([]float32, len(vec.Values))
	copy(valuesCopy, vec.Values)
	var metaCopy map[string]string
	if vec.Meta != nil {
		metaCopy = make(map[string]string, len(vec.Meta))
		for k, v := range vec.Meta {
			metaCopy[k] = v
		}
	}
	return models.Vector{ID: vec.ID, Values: valuesCopy, Meta: metaCopy}
}

// ResetForTest forgets every table without touching the disk. Intended for tests.
func ResetForTest() {
	mu.Lock()
	defer mu.Unlock()
	closeAllLocked()
}

// TableNames lists the tables that are loaded.
func TableNames() []string {
	mu.RLock()
	defer mu.RUnlock()
	names := make([]string, 0, len(tables))
	for name := range tables {
		names = append(names, name)
	}
	return names
}
