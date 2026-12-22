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

// PutBatch stores vecs in one step: after an error or a crash either all of them
// are stored or none are. It creates the table if needed. applied, if not nil, gets
// the stored vectors while searches are held off, and must not modify them.
func PutBatch(name string, vecs []models.Vector, applied func([]models.Vector)) error {
	if err := ValidateTableName(name); err != nil {
		return err
	}
	if len(vecs) == 0 {
		return nil
	}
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

// Delete removes a vector and reports whether it existed. applied, if not nil, is
// called after the removal while searches are held off.
func Delete(name, id string, applied func()) (bool, error) {
	if err := ValidateTableName(name); err != nil {
		return false, err
	}
	t := lookup(name)
	if t == nil {
		return false, nil
	}
	return t.delete(id, applied)
}

// DeleteVector removes a vector and reports whether it existed.
func DeleteVector(table, id string) (bool, error) {
	return Delete(table, id, nil)
}

// View calls fn with a table's vectors and reports whether the table exists. The
// map is only valid during the call. The vectors stay valid but are shared: fn
// must not modify them.
func View(name string, fn func(vectors map[string]models.Vector)) bool {
	t := lookup(name)
	if t == nil {
		return false
	}
	t.dataMu.RLock()
	defer t.dataMu.RUnlock()
	fn(t.vectors)
	return true
}

// GetTable returns a deep copy of a table.
func GetTable(table string) (map[string]models.Vector, bool) {
	var out map[string]models.Vector
	ok := View(table, func(vectors map[string]models.Vector) {
		out = make(map[string]models.Vector, len(vectors))
		for id, vec := range vectors {
			out[id] = cloneVector(vec)
		}
	})
	return out, ok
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
