package storage

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/Himneesh-Kalra/go-vector-db/server/models"
)

const (
	logName      = "wal"
	snapshotName = "snapshot"
	tmpSuffix    = ".tmp"

	snapshotChunk = 4 << 20 // approximate payload size of a snapshot record
)

// snapshotMin is the smallest log that is worth replacing with a snapshot.
var snapshotMin int64 = 64 << 20

// table is one table in memory, with its log and snapshot on disk.
type table struct {
	name string
	dir  string

	// writeMu orders writers and is held while they wait for the disk. It guards
	// everything below. A writer also takes dataMu to change vectors, so readers
	// need only dataMu and never wait for the disk.
	writeMu      sync.Mutex
	log          *walLog
	dims         map[int]int // how many vectors there are of each size
	nextSnapshot int64       // log size at which to write the next snapshot

	dataMu  sync.RWMutex
	vectors map[string]models.Vector // a stored vector is replaced, never modified
}

// openTable loads the table in dir, creating its log if there is none.
func openTable(name, dir string) (*table, error) {
	t := &table{name: name, dir: dir, dims: make(map[int]int), vectors: make(map[string]models.Vector)}
	apply := func(o op) { o.applyTo(t.vectors) }

	size, err := readSnapshot(filepath.Join(dir, snapshotName), apply)
	if err != nil {
		return nil, fmt.Errorf("snapshot: %w", err)
	}
	if t.log, err = openLog(filepath.Join(dir, logName), apply); err != nil {
		return nil, fmt.Errorf("log: %w", err)
	}
	if err := syncDir(dir); err != nil {
		t.log.close()
		return nil, err
	}
	for _, vec := range t.vectors {
		t.dims[len(vec.Values)]++
	}
	t.nextSnapshot = max(snapshotMin, size)
	return t, nil
}

func (t *table) put(vecs []models.Vector, applied func([]models.Vector)) error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	if err := t.checkDims(vecs); err != nil {
		return err
	}
	stored := make([]models.Vector, len(vecs))
	for i, vec := range vecs {
		stored[i] = cloneVector(vec)
	}
	if err := t.log.append(encodePut(stored)); err != nil {
		return fmt.Errorf("failed to save table %s: %w", t.name, err)
	}

	t.dataMu.Lock()
	for _, vec := range stored {
		t.forgetDim(vec.ID)
		t.dims[len(vec.Values)]++
		t.vectors[vec.ID] = vec
	}
	if applied != nil {
		applied(stored)
	}
	t.dataMu.Unlock()

	t.snapshotIfDue()
	return nil
}

func (t *table) delete(id string, applied func()) (bool, error) {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	if _, ok := t.vectors[id]; !ok {
		return false, nil
	}
	if err := t.log.append(encodeDelete([]string{id})); err != nil {
		return false, fmt.Errorf("failed to save table %s after delete: %w", t.name, err)
	}

	t.dataMu.Lock()
	t.forgetDim(id)
	delete(t.vectors, id)
	if applied != nil {
		applied()
	}
	t.dataMu.Unlock()

	t.snapshotIfDue()
	return true, nil
}

func (t *table) forgetDim(id string) {
	old, ok := t.vectors[id]
	if !ok {
		return
	}
	n := len(old.Values)
	if t.dims[n]--; t.dims[n] == 0 {
		delete(t.dims, n)
	}
}

// checkDims rejects vecs unless they all have the table's size. The vectors they
// replace do not count towards it. An imported table can hold several sizes; the
// most common one is then the table's, or the smaller of two equally common.
func (t *table) checkDims(vecs []models.Vector) error {
	replaced := make(map[int]int)
	seen := make(map[string]bool, len(vecs))
	for _, vec := range vecs {
		if old, ok := t.vectors[vec.ID]; ok && !seen[vec.ID] {
			replaced[len(old.Values)]++
		}
		seen[vec.ID] = true
	}
	dim, most := 0, 0
	for n, count := range t.dims {
		count -= replaced[n]
		if n != 0 && count > 0 && (count > most || (count == most && n < dim)) {
			dim, most = n, count
		}
	}
	for _, vec := range vecs {
		if dim == 0 {
			dim = len(vec.Values)
		}
		if len(vec.Values) != dim {
			return fmt.Errorf("%w: table %q holds vectors of size %d, got %d", ErrDimensionMismatch, t.name, dim, len(vec.Values))
		}
	}
	return nil
}

func (t *table) snapshotIfDue() {
	if t.log.size <= t.nextSnapshot {
		return
	}
	if err := t.snapshot(); err != nil {
		// The data is safe in the log, so the write that got here still succeeded.
		log.Printf("table %s: snapshot failed, keeping the log: %v", t.name, err)
		t.nextSnapshot = t.log.size + snapshotMin
	}
}

// snapshot saves the whole table and empties the log. A crash between the two is
// harmless: replaying the old log over the new snapshot changes nothing. The
// caller holds writeMu, or is the only user of t.
func (t *table) snapshot() error {
	size, err := writeSnapshot(t.dir, t.vectors)
	if err != nil {
		return err
	}
	t.nextSnapshot = max(snapshotMin, size)
	return t.log.reset()
}

// readSnapshot passes the records of the snapshot at path to apply and returns
// its size. A missing snapshot has no records.
func readSnapshot(path string, apply func(op)) (int64, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	_, torn, err := scan(bufio.NewReaderSize(f, 1<<20), info.Size(), apply)
	if err == nil && torn { // snapshots are renamed into place only when complete
		err = fmt.Errorf("%w: file is cut short", errCorrupt)
	}
	return info.Size(), err
}

// writeSnapshot atomically replaces the snapshot in dir and returns its size.
func writeSnapshot(dir string, vectors map[string]models.Vector) (int64, error) {
	path := filepath.Join(dir, snapshotName)
	f, err := os.Create(path + tmpSuffix)
	if err != nil {
		return 0, err
	}
	defer os.Remove(path + tmpSuffix)
	defer f.Close()

	w := bufio.NewWriterSize(f, 1<<20)
	size := int64(len(fileMagic))
	w.WriteString(fileMagic) // bufio reports a failed write from Flush

	var chunk []models.Vector
	chunkSize := 0
	flush := func() {
		if len(chunk) == 0 {
			return
		}
		n, _ := w.Write(frame(encodePut(chunk)))
		size += int64(n)
		chunk, chunkSize = chunk[:0], 0
	}
	for _, vec := range vectors {
		chunk = append(chunk, vec)
		chunkSize += len(vec.ID) + 4*len(vec.Values)
		for k, v := range vec.Meta {
			chunkSize += len(k) + len(v)
		}
		if chunkSize >= snapshotChunk {
			flush()
		}
	}
	flush()
	if err := w.Flush(); err != nil {
		return 0, err
	}
	if err := f.Sync(); err != nil {
		return 0, err
	}
	if err := os.Rename(path+tmpSuffix, path); err != nil {
		return 0, err
	}
	return size, syncDir(dir)
}

// syncDir makes files created in or renamed into dir survive a power loss.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
