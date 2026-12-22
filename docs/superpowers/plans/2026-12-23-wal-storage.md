# WAL Storage Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Replace whole-file JSON rewrites with a per-table write-ahead log and snapshots.

**Architecture:** `storage` keeps its package-level API. Each table owns a directory with a
log and a snapshot, a writer lock held during disk work, and a data lock held only to
apply changes or search. `db` updates the search index inside storage's data lock.

**Tech Stack:** Go standard library only.

**Spec:** `docs/superpowers/specs/2026-12-23-wal-storage-design.md`

## Global Constraints

- No new dependencies. HTTP, TCP, CLI and config behaviour unchanged.
- Sync before confirming. Snapshot when the log exceeds both 64 MB and the snapshot.
- Checksums CRC-32C, little-endian. Damaged tables: files untouched, writes refused.
- Tests first. Nothing is committed until the user asks.

## Review Focus

- Snapshot replaced but log not emptied (crash between): same data after restart (Task 2).
- Disk full during append: error returned, earlier data intact, later writes work (Task 2).
- Deleted vectors reappearing from the old JSON after restart (Task 3).
- Two servers on one data folder: the second refuses to start (Task 3).
- Failed first insert into a new table leaves no phantom table (Task 2).

## Files (server/)

| File | Responsibility |
|---|---|
| `storage/record.go` | Encode, decode and scan records |
| `storage/log.go` | Append with rollback, recover, cut unfinished tail |
| `storage/table.go` | Validate, write, apply, snapshot one table |
| `storage/storage.go` | Errors, table registry, public API |
| `storage/load.go` | Startup, JSON import, data folder lock |
| `db/search.go` | Use the new API; remove its table locks |

`storage/store.go` is removed; its functions move to `storage.go`.

## Tasks

### Task 1: Records and log
**Produces:** `encodePut([]models.Vector) []byte`, `encodeDelete([]string) []byte`,
`scan(r io.Reader, size int64, apply func(op)) (end int64, torn bool, err error)`,
`openLog(path string, apply func(op)) (*log, error)`, `(*log).append(payload []byte) error`.
- [ ] Failing tests: round trip with metadata; cutting the log at every byte of the last
  record keeps all earlier records and appends still work; zero-filled tail is cut; a
  flipped byte in the middle returns an error and leaves the file unchanged; removed
  bytes are saved to `wal.cut`; failed write or sync rolls back; failed rollback refuses writes.
- [ ] Implement; `go test ./storage` passes.

### Task 2: Tables
**Produces:** `PutBatch(table string, vecs []models.Vector, applied func([]models.Vector)) error`,
`Delete(table, id string, applied func()) (bool, error)`,
`View(table string, fn func(map[string]models.Vector)) bool`.
Existing `InsertVector`, `DeleteVector`, `GetTable`, `LoadAll`, `ResetForTest` keep their signatures.
- [ ] Failing tests: data survives `LoadAll`; batch is all-or-nothing on a size mismatch;
  snapshot empties the log and reloads the same data; old log over a new snapshot reloads
  the same data; failed first insert leaves no table; searches run while a write is syncing.
- [ ] Implement; existing storage tests pass.

### Task 3: Startup
- [ ] Failing tests: JSON import keeps vectors and the original file; deletes stay deleted
  after restart; `server/data` samples import equal; damage in one table leaves others
  usable; leftover temporary files are removed; a second lock on the folder fails.
- [ ] Implement.

### Task 4: Connect `db`
- [ ] Update the disk test to check through `LoadAll`. Remove `tableLocks`; update the index
  in the `applied` callbacks and search inside `View`.
- [ ] `go vet ./... && go test -race -count=1 ./...` passes.

### Task 5: Prove it
- [ ] Subprocess test: `kill -9` during writes, restart, every confirmed write present.
- [ ] Benchmark median insert at 100 and 100,000 vectors: within twice.
- [ ] Run the real server binary and CLI against a temporary folder; update the README's storage notes.
