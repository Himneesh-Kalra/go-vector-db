package storage

import (
	"encoding/json"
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

	// ErrTableDamaged is returned when a table's file could not be loaded.
	ErrTableDamaged = errors.New("table file is damaged")

	DataDir string

	mu    sync.RWMutex
	Store = make(map[string]map[string]models.Vector)

	// damaged holds tables whose files failed to load. Writing to one would
	// replace the file and lose whatever it still contains.
	damaged = make(map[string]error)

	tableNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)
)

// ValidateTableName checks that table is safe to use as a filename stem under DataDir.
func ValidateTableName(table string) error {
	if !tableNamePattern.MatchString(table) {
		return fmt.Errorf("%w: %q (must match %s)", ErrInvalidTableName, table, tableNamePattern.String())
	}
	return nil
}

// checkNewTableLocked reports whether table may be created. The caller holds mu.
func checkNewTableLocked(table string) error {
	for name, err := range damaged {
		if strings.EqualFold(name, table) {
			return fmt.Errorf("%w: %q could not be loaded, fix or move its file and restart: %v", ErrTableDamaged, name, err)
		}
	}
	// Table files must stay distinct on case-insensitive filesystems.
	for name := range Store {
		if name != table && strings.EqualFold(name, table) {
			return fmt.Errorf("%w: %q differs from existing table %q only in case", ErrTableNameConflict, table, name)
		}
	}
	return nil
}

// cloneTable returns a shallow copy of a table map (slices copied to prevent caller aliasing).
func cloneTable(src map[string]models.Vector) map[string]models.Vector {
	dst := make(map[string]models.Vector, len(src))
	for id, vec := range src {
		valuesCopy := make([]float32, len(vec.Values))
		copy(valuesCopy, vec.Values)
		var metaCopy map[string]string
		if vec.Meta != nil {
			metaCopy = make(map[string]string, len(vec.Meta))
			for k, v := range vec.Meta {
				metaCopy[k] = v
			}
		}
		dst[id] = models.Vector{
			ID:     vec.ID,
			Values: valuesCopy,
			Meta:   metaCopy,
		}
	}
	return dst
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
	return models.Vector{
		ID:     vec.ID,
		Values: valuesCopy,
		Meta:   metaCopy,
	}
}

func LoadAll() error {
	mu.Lock()
	defer mu.Unlock()

	if _, err := os.Stat(DataDir); os.IsNotExist(err) {
		if err := os.MkdirAll(DataDir, 0755); err != nil {
			return fmt.Errorf("failed to create data directory %s: %w", DataDir, err)
		}
		fmt.Println("Created missing data directory:", DataDir)
	}

	files, err := filepath.Glob(filepath.Join(DataDir, "*.json"))
	if err != nil {
		return err
	}

	loaded := make(map[string]map[string]models.Vector, len(files))
	damaged = make(map[string]error)
	for _, file := range files {
		base := filepath.Base(file)
		table := base[:len(base)-len(".json")]
		if err := ValidateTableName(table); err != nil {
			fmt.Println("Skipping invalid table file", file)
			continue
		}

		data, err := os.ReadFile(file)
		if err != nil {
			fmt.Println("Failed to read file", file, err)
			damaged[table] = err
			continue
		}

		var vectors map[string]models.Vector
		if err := json.Unmarshal(data, &vectors); err != nil {
			fmt.Println("Failed to parse", file, err)
			damaged[table] = err
			continue
		}
		if vectors == nil {
			vectors = make(map[string]models.Vector)
		}
		loaded[table] = vectors
	}
	Store = loaded
	return nil
}

// SaveTable atomically writes a single table to disk. Caller must NOT hold mu.
func SaveTable(table string) error {
	if err := ValidateTableName(table); err != nil {
		return err
	}

	mu.RLock()
	tableData, ok := Store[table]
	if !ok {
		mu.RUnlock()
		return fmt.Errorf("no such table: %s", table)
	}
	data, err := json.MarshalIndent(tableData, "", "  ")
	mu.RUnlock()
	if err != nil {
		return err
	}

	return writeFileAtomic(filepath.Join(DataDir, table+".json"), data)
}

func writeFileAtomic(targetPath string, data []byte) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".vecdb-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return err
	}
	tmpPath = ""
	return nil
}
