package storage

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

const (
	droppingSuffix = ".dropping"
	droppedSuffix  = ".dropped"
)

// Drop removes a table and its files. dropped, if not nil, is called while searches
// are held off, before the name can be used again.
func Drop(name string, dropped func()) error {
	t, err := find(name)
	if err != nil {
		return err
	}
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	if t.dropped {
		return notFound(name)
	}
	if err := t.moveAway(); err != nil {
		return fmt.Errorf("failed to drop table %s: %w", name, err)
	}

	t.dataMu.Lock()
	t.dropped = true
	t.vectors, t.meta, t.dims = nil, nil, nil
	if dropped != nil {
		dropped()
	}
	t.dataMu.Unlock()

	// The table is gone from here on. What is left of its files is removed at the
	// next start if it cannot be removed now.
	t.log.close()
	if err := os.RemoveAll(t.dir + droppingSuffix); err != nil {
		log.Printf("table %s: dropped, but some files are left: %v", name, err)
	}

	mu.Lock()
	delete(tables, name)
	mu.Unlock()
	return nil
}

// moveAway renames the table's folder, so that it is not loaded again, and the JSON
// file it may have been imported from, so that it is not imported again.
func (t *table) moveAway() error {
	old := filepath.Join(DataDir, t.name+oldTableSuffix)
	if err := os.Rename(old, old+droppedSuffix); err == nil {
		// This must reach the disk first, or a crash could bring the old data back.
		if err := syncDir(DataDir); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.RemoveAll(t.dir + droppingSuffix); err != nil {
		return err
	}
	if err := os.Rename(t.dir, t.dir+droppingSuffix); err != nil {
		return err
	}
	if err := syncDir(filepath.Dir(t.dir)); err != nil {
		return errors.Join(err, os.Rename(t.dir+droppingSuffix, t.dir))
	}
	return nil
}
