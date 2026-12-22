# Storage rework: write-ahead log and snapshots

Date: 2026-12-23. Status: approved.

## Why

VecDB should be usable as the store in a RAG pipeline. Today every insert or delete
rewrites the whole table as indented JSON, so writes slow down as a table grows
(one insert took 180 ms at 20,000 vectors of 128 dimensions). RAG embeddings are
several times larger. Storage comes first; the RAG features are built on it.

## Goals

- Insert and delete time does not grow with table size.
- A write that VecDB has confirmed survives a crash or power loss.
- A crash during a write never damages earlier data.
- Searches do not copy the table.
- Existing JSON tables carry over without manual steps.

## Not in this step

Returning metadata in search results, filtering, a batch insert API, a better index
(HNSW), authentication, saving the LSH index to disk, data larger than memory,
replication. The HTTP API, TCP commands, CLI and config files do not change.

It would be a failure if this were faster but could silently drop or restore data.

## Approaches considered

| Approach | Trade-off |
|---|---|
| **Own write-ahead log and snapshots** (chosen) | No new dependency and the engine is part of VecDB; crash recovery is ours to get right and test |
| Embedded key-value store (bbolt) | Less code and lower risk; the core of the database is a library |
| One binary file per table, rewritten each time | Smallest change; writes still slow down as a table grows |

## Design

### Files

    data_dir/
      LOCK
      tables/<table>/snapshot
      tables/<table>/wal

Each table has its own files, so a damaged table does not affect the others.
`LOCK` is held for the life of the process (`flock`). A second server using the same
`data_dir` refuses to start.

### File format

Both files start with a magic value and a format version, then a series of records:

    length (4 bytes) | checksum of length (4) | checksum of payload (4) | payload

Integers are little-endian and checksums are CRC-32C. A payload holds one operation:

- **put**: one or more vectors, each with ID, float32 values and metadata
- **delete**: one or more IDs

One record is all-or-nothing, so a batch of vectors is applied fully or not at all.
A snapshot holds only put records.

### Writing

1. Validate (table name, dimension) before touching the disk.
2. Append the record to the log.
3. Sync to disk.
4. Apply to memory and the search index.
5. Confirm to the client.

If the append or sync fails, the log is cut back to its previous length and the client
gets an error. If that also fails, the table refuses writes until the server restarts.

Go's `File.Sync` asks macOS for a full flush, so a single insert costs a few
milliseconds there however small it is. Writing many vectors in one record shares one
sync. The storage layer offers this now; the batch API comes later.

### Snapshots

When a table's log is larger than both 64 MB and its snapshot, VecDB writes a new
snapshot to a temporary file, syncs it, renames it over the old one, syncs the
directory, then empties the log. A crash between the rename and the emptying is
harmless: replaying the old log over the new snapshot gives the same result.

Writes to that table wait while its snapshot is written. Searches continue.

### Startup and recovery

For each table: load the snapshot, then replay the log. Temporary files and half-built
import directories left by a crash are removed first. A new table's directory is synced
before its first write is confirmed; a table with no snapshot, or a log that ends inside
its header, simply has no records yet.

- **Unfinished last record** (the file ends partway through it, its payload checksum
  fails at the very end, or only zero bytes remain): cut it off, log a warning and
  continue. This is what a crash during a write leaves. Damage to the last record from
  any other cause looks the same, so the removed bytes are saved next to the log.
- **Any other bad record, or a bad snapshot**: the table is marked damaged. Its files
  are left untouched and writes to it are refused, as happens today.

### Locking and memory

Each table has two locks: one orders writers and is held during disk work; one guards
the in-memory data and is held only to apply a change or to search. Searches therefore
do not wait for disk syncs.

Stored vectors are never changed in place (an update replaces them), so search reads
them directly instead of cloning the table. `GETALL` still returns a copy.

The current dimension check scans the whole table on every insert. Each table will
instead keep a running count per dimension.

### Moving from JSON

On startup, a `<table>.json` with no `tables/<table>/` directory is imported: the
snapshot is built in a temporary directory and renamed into place. The JSON file is
left where it is and ignored from then on, so deleted vectors do not come back.
An unreadable JSON file marks its table damaged. Table names that differ only in case
remain rejected.

Going back to the old version would show the JSON files as they were at import time.
Writes made after that would not appear.

## How we will know it works

- Every existing behaviour test passes (tests that read the JSON files are updated).
- Cutting a log at every byte position of its last record still recovers all earlier
  records.
- A server killed with `kill -9` during many writes restarts with every confirmed
  write present.
- A flipped byte in the middle of a log marks only that table damaged.
- Median insert time at 100,000 vectors is within twice that at 100 vectors.
- Importing the sample tables in `server/data` gives the same vectors.
- `go test -race ./...` passes.

## Left to the builder

Package layout and names, the exact payload encoding, and how tests inject disk
failures.
