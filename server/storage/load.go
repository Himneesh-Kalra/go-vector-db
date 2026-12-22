package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

const (
	tablesDirName   = "tables"
	lockName        = "LOCK"
	importingSuffix = ".importing"
	oldTableSuffix  = ".json"
)

// lockFile holds the lock on DataDir while its tables are loaded.
var lockFile *os.File

// LoadAll locks DataDir and loads every table in it, replacing what is in memory.
// Tables from versions that stored JSON files are imported first.
func LoadAll() error {
	mu.Lock()
	defer mu.Unlock()
	closeAllLocked()

	tablesDir := filepath.Join(DataDir, tablesDirName)
	if err := os.MkdirAll(tablesDir, 0755); err != nil {
		return fmt.Errorf("failed to create data directory: %w", err)
	}
	var err error
	if lockFile, err = lockDir(DataDir); err != nil {
		return err
	}
	if err := removeLeftovers(tablesDir); err != nil {
		return err
	}
	if err := importJSONLocked(tablesDir); err != nil {
		return err
	}
	return loadTablesLocked(tablesDir)
}

// lockDir makes sure that no other process uses dir. Closing the file unlocks it,
// and so does the end of the process.
func lockDir(dir string) (*os.File, error) {
	path := filepath.Join(dir, lockName)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%s is in use by another VecDB server", dir)
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return f, nil
}

// removeLeftovers deletes imports and snapshots that a crash interrupted, and
// finishes interrupted drops.
func removeLeftovers(tablesDir string) error {
	imports, err := filepath.Glob(filepath.Join(tablesDir, "*"+importingSuffix))
	if err != nil {
		return err
	}
	snapshots, err := filepath.Glob(filepath.Join(tablesDir, "*", snapshotName+tmpSuffix))
	if err != nil {
		return err
	}
	drops, err := filepath.Glob(filepath.Join(tablesDir, "*"+droppingSuffix))
	if err != nil {
		return err
	}
	for _, path := range slices.Concat(imports, snapshots, drops) {
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	return nil
}

// importJSONLocked converts each JSON table that has no directory yet. The JSON
// file is kept, and ignored once the directory exists.
func importJSONLocked(tablesDir string) error {
	files, err := filepath.Glob(filepath.Join(DataDir, "*"+oldTableSuffix))
	if err != nil {
		return err
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), oldTableSuffix)
		if err := ValidateTableName(name); err != nil {
			log.Println("Skipping invalid table file", file)
			continue
		}
		dir := filepath.Join(tablesDir, name)
		if _, err := os.Stat(dir); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}

		vectors, err := readJSONTable(file)
		if err != nil {
			log.Printf("Table %s is damaged and will not be used: %v", name, err)
			damaged[name] = err
			continue
		}
		if err := importTable(dir, vectors); err != nil {
			return fmt.Errorf("import %s: %w", file, err)
		}
		log.Printf("Imported table %s (%d vectors) from %s, which is no longer used", name, len(vectors), file)
	}
	return nil
}

func readJSONTable(file string) (map[string]models.Vector, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var vectors map[string]models.Vector
	if err := json.Unmarshal(data, &vectors); err != nil {
		return nil, err
	}
	for id, vec := range vectors {
		vec.ID = id
		vectors[id] = vec
	}
	return vectors, nil
}

func importTable(dir string, vectors map[string]models.Vector) error {
	tmp := dir + importingSuffix
	if err := makeTableDir(tmp); err != nil {
		return err
	}
	if _, err := writeSnapshot(tmp, vectors); err != nil {
		return err
	}
	if err := os.Rename(tmp, dir); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dir))
}

func loadTablesLocked(tablesDir string) error {
	entries, err := os.ReadDir(tablesDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name, dir := entry.Name(), filepath.Join(tablesDir, entry.Name())
		if !entry.IsDir() || ValidateTableName(name) != nil {
			log.Println("Skipping", dir, "which is not a table")
			continue
		}
		t, err := openTable(name, dir)
		if err != nil {
			log.Printf("Table %s is damaged and will not be used: %v", name, err)
			damaged[name] = err
			continue
		}
		tables[name] = t
	}
	return nil
}

func closeAllLocked() {
	for _, t := range tables {
		t.log.close()
	}
	if lockFile != nil {
		lockFile.Close()
		lockFile = nil
	}
	tables = make(map[string]*table)
	damaged = make(map[string]error)
}
