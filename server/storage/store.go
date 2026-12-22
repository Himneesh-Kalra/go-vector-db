package storage

import (
	"fmt"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

func InsertVector(table string, vec models.Vector) error {
	if err := ValidateTableName(table); err != nil {
		return err
	}

	mu.Lock()
	if _, ok := Store[table]; !ok {
		if err := checkNewTableLocked(table); err != nil {
			mu.Unlock()
			return err
		}
	}
	if dim := models.DominantDim(Store[table], vec.ID); dim != 0 && len(vec.Values) != dim {
		mu.Unlock()
		return fmt.Errorf("%w: table %q holds vectors of size %d, got %d", ErrDimensionMismatch, table, dim, len(vec.Values))
	}
	existedTable := false
	if _, ok := Store[table]; !ok {
		Store[table] = make(map[string]models.Vector)
	} else {
		existedTable = true
	}
	prev, hadPrev := Store[table][vec.ID]
	Store[table][vec.ID] = cloneVector(vec)
	mu.Unlock()

	if err := SaveTable(table); err != nil {
		// Roll back in-memory mutation if persistence fails.
		mu.Lock()
		if tableData, ok := Store[table]; ok {
			if hadPrev {
				tableData[vec.ID] = prev
			} else {
				delete(tableData, vec.ID)
			}
			if !existedTable && len(tableData) == 0 {
				delete(Store, table)
			}
		}
		mu.Unlock()
		return fmt.Errorf("failed to save table %s: %w", table, err)
	}
	return nil
}

func DeleteVector(table string, id string) (bool, error) {
	if err := ValidateTableName(table); err != nil {
		return false, err
	}

	mu.Lock()
	tableData, ok := Store[table]
	if !ok {
		mu.Unlock()
		return false, nil
	}
	prev, exists := tableData[id]
	if !exists {
		mu.Unlock()
		return false, nil
	}
	delete(tableData, id)
	mu.Unlock()

	if err := SaveTable(table); err != nil {
		// Roll back in-memory deletion if persistence fails.
		mu.Lock()
		if tableData, ok := Store[table]; ok {
			tableData[id] = prev
		}
		mu.Unlock()
		return false, fmt.Errorf("failed to save table %s after delete: %w", table, err)
	}
	return true, nil
}

func GetTable(table string) (map[string]models.Vector, bool) {
	if err := ValidateTableName(table); err != nil {
		return nil, false
	}

	mu.RLock()
	defer mu.RUnlock()
	data, ok := Store[table]
	if !ok {
		return nil, false
	}
	return cloneTable(data), true
}

// ResetForTest clears the in-memory store. Intended for tests.
func ResetForTest() {
	mu.Lock()
	defer mu.Unlock()
	Store = make(map[string]map[string]models.Vector)
	damaged = make(map[string]error)
}
