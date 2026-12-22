# What changed in VecDB

This covers everything done to the project in the week up to 23 December 2026. Before that,
the last change was from June 2025.

It is written to be read from top to bottom. Each part says what was wrong, what was done,
how it works in plain words, and how it was checked. File names are there for when you want
to look at the code.

**Contents**

1. [The short version](#1-the-short-version)
2. [A few words you need](#2-a-few-words-you-need)
3. [Step 1: bugs that lost data or gave wrong answers](#3-step-1-bugs-that-lost-data-or-gave-wrong-answers)
4. [Step 2: a new way to store data](#4-step-2-a-new-way-to-store-data)
5. [Step 3: exact search](#5-step-3-exact-search)
6. [Step 4: HNSW search](#6-step-4-hnsw-search)
7. [Step 5: the RAG API](#7-step-5-the-rag-api)
8. [How a request travels through the code](#8-how-a-request-travels-through-the-code)
9. [What you must know when upgrading](#9-what-you-must-know-when-upgrading)
10. [All measurements](#10-all-measurements)
11. [How it was tested](#11-how-it-was-tested)
12. [What is still missing](#12-what-is-still-missing)
13. [Every file, and why it changed](#13-every-file-and-why-it-changed)

---

## 1. The short version

| | Before | Now |
|---|---|---|
| Saving one vector | Rewrote the whole table: 180 ms at 20,000 vectors, slower as it grew | About 4 ms, whatever the table's size |
| A crash while saving | Could destroy the whole table file | Nothing confirmed is lost |
| Finding the true nearest vectors | 22–41% of them, with the old LSH settings | 100% with exact search; 99% or more with HNSW on text-like data |
| Adding many vectors | One per request, about 250 per second | Thousands per request, 8,000 to 23,000 per second |
| Search results | ID, score and the full vector | ID, score, and the text and metadata you stored |
| Searching in one document or user | Not possible | `filter` |
| Deleting a document | One request per chunk | One request |
| Mistakes in a request | Often an empty result | A clear error |
| Automated tests | A few, for the search code | Storage, search, API and CLI, including forced kills |

The work was done in five steps, and each one builds on the one before:

| Step | Commit |
|---|---|
| 1. Fix bugs | `1115835` (on GitHub) |
| 2. New storage | `c408fb2` |
| 3. Exact search | `d4950fb` |
| 4. HNSW search | `43b831b` |
| 5. RAG API | the newest one, "Add RAG API" once it is committed |

---

## 2. A few words you need

- **Vector:** a list of numbers that stands for the meaning of something, such as a piece of
  text. Similar meanings give vectors that point in similar directions.
- **Embedding model:** the program that turns text into a vector. VecDB does not contain
  one. The example uses `nomic-embed-text`, which makes vectors of 768 numbers.
- **Chunk:** a piece of a document, usually a few paragraphs. You store one vector per chunk.
- **Cosine similarity, or score:** how much two vectors point the same way. 1 is the same
  direction, 0 is unrelated.
- **Top-k:** the `k` best results of a search.
- **RAG** (retrieval-augmented generation): find the chunks that fit a question, then give
  them to a language model so that it answers from your documents and not from memory.
- **Metadata, or `meta`:** labels stored with a vector, such as its text and source file.
- **Index:** extra data that makes finding things fast, like the index of a book.
- **Lock:** a "please wait" sign, so that two things do not change the same data at once.

---

## 3. Step 1: bugs that lost data or gave wrong answers

Commit `1115835`.

### In the server

**Table names changed by themselves.** The web framework, Fiber, reuses its memory between
requests. VecDB kept a table's name by pointing at that memory. When the next request came
in, the name of an existing table could turn into other letters, and the table seemed to
vanish. *Fix:* the `Immutable` setting, which makes Fiber hand out real copies.

**Two requests at once could lose data.** Nothing stopped two inserts from changing a table
together. The program could crash, or one insert could overwrite the other's file.
*Fix:* a lock per table.

**New vectors were invisible to LSH search.** The LSH index was built by the first search and
never updated. *Fix:* every insert and delete now updates the index.

**A search with another vector size broke the index for every table.** All tables shared one
set of random planes, which were thrown away whenever a query had a different size.
*Fix:* each table has its own.

**Mixed vector sizes were accepted.** You could put a vector of 3 numbers in a table of 768.
Those can never be compared. *Fix:* the insert is refused with a clear message.

**`Docs` and `docs` were two tables sharing one file.** On a Mac, those two file names are the
same file, so the tables overwrote each other. *Fix:* the second name is refused.

**A damaged file was overwritten.** If a table's file could not be read, VecDB skipped it. The
next insert then replaced it with a new, almost empty one. *Fix:* the table is marked as
damaged and its file is left alone, so that you can still repair it.

**LSH returned fewer results than you asked for.** *Fix:* if it finds too few candidates, it
looks through the whole table.

**Unsafe table names.** A name such as `../secret` could reach files outside the data folder.
*Fix:* only letters, digits, `_` and `-` are allowed.

### In the CLI

The screen got scrambled because two parts of the program wrote to it at the same time: the
prompt, and a background listener that printed replies whenever they arrived.

*Fix:* the CLI was rebuilt around one simple rule: **send a command, wait for its whole
reply, print it, then show the prompt again.** The terminal is also put back to normal on
every way out, and you can now pipe commands into it:

```bash
echo "GETALL docs" | vecdb-cli
```

---

## 4. Step 2: a new way to store data

Commit `c408fb2`. Design: `docs/superpowers/specs/2026-12-23-wal-storage-design.md`.

### The problem

Each table was one JSON file. Adding one vector meant writing the entire file again. Think of
copying out a whole notebook because you added one line. It got slower with every vector, and
a crash in the middle of the copying left you with half a notebook.

### The idea: a diary and a photo

- **The log (`wal`) is a diary.** Every change is written as a new line at the end: "stored
  a", "deleted b". Adding a line is quick however thick the diary is. WAL stands for
  *write-ahead log*.
- **The snapshot is a photo** of the whole table at one moment. When the diary gets thick
  (more than 64 MB, and more than the last photo), VecDB takes a new photo and starts an
  empty diary.

When the server starts, it looks at the photo and then repeats the diary's lines. That gives
exactly the table you had.

```
data_dir/tables/docs/snapshot   the photo
data_dir/tables/docs/wal        everything since
```

### Why confirmed data survives

**It waits for the disk.** Normally, "written" means the operating system *will* write it
soon. VecDB asks the disk to really finish (`fsync`) before it says "stored". This is most of
the 4 ms.

**Every record has a checksum.** That is a small number computed from the data. If one byte
changes, the number no longer fits, and VecDB notices.

**It knows an unfinished write from damage.** A broken *last* record means that the server
stopped while writing it. You were never told that it was stored, so it is cut off, and its
bytes are kept in `wal.cut`. A broken record in the *middle* means real damage. That table is
then blocked instead of guessed at, while the others keep working.

**Only one server per folder.** A `LOCK` file stops two servers from writing to the same data.

### Searches do not wait for the disk

Each table has two locks. The *writer lock* puts writers in line, and is held while waiting
for the disk. The *data lock* is held only for the instant in which the change is made in
memory. Searches need only the second one.

### Old tables

A `<table>.json` file is imported at the first start. The file itself is kept.

---

## 5. Step 3: exact search

Commit `d4950fb`. Design: `docs/superpowers/specs/2026-12-23-hnsw-search-design.md`.

### The problem

The load test showed that LSH, with the settings in use, found only 22–41% of the true
nearest vectors. For RAG that means that the paragraph with the answer is often missing.

### What exact search does

It compares the question with **every** vector. That cannot miss anything, so the only
question is speed. Four things make it fast:

1. **Vectors are scaled to length 1 when stored.** Cosine similarity then becomes one simple
   sum of products, with no square roots.
2. **They lie next to each other in memory.** Reading straight ahead is much faster for a
   processor than jumping around. (`server/search/block.go`)
3. **The sum is done four numbers at a time,** and all processor cores share the table.
4. **Only the best `k` are remembered,** in a small structure called a heap. There is no need
   to sort 100,000 scores to find 10. (`server/search/topk.go`)

Result: 100,000 vectors of 768 numbers in under 5 ms. It is the default.

---

## 6. Step 4: HNSW search

Commit `43b831b`.

### Why have it, if exact search is always right?

Exact search does twice the work for twice the vectors, and every search uses all cores.
With 32 clients at once, a search took 118 ms. HNSW took 7 ms in the same test.

### How it works

HNSW stands for *hierarchical navigable small world*. Think of finding a house in an unknown
country:

1. Start on the **motorways**: few places, long distances. Go to the one nearest your goal.
2. Take the **main roads** from there, and get closer.
3. Finish on the **local streets**, looking at the houses around you.

Every vector is a place, linked to about 16 near ones (twice as many on the lowest layer). A
few vectors are also on the higher layers, which are the motorways. A search looks at a small
part of the table and still ends up in the right area. It can miss a result now and then,
which is why it is called *approximate*.

### Choices made for VecDB

- **Tables under 20,000 vectors do not use it.** Exact search is already quick there.
- **The graph is built in the background.** The server answers at once. Vectors that are not
  in the graph yet are compared one by one, so a new vector is always found by the next search.
- **Deleted vectors stay as stepping stones** until a fifth of the graph is dead. Then a new
  graph is built and swapped in. They never show up in results.
- **Identical vectors share one place.** Without this, a page footer repeated 500 times forms
  a closed group whose members only link to each other, and hides everything near it. This
  was found in testing.
- **The graph is not saved.** It is built again after each start: about 28 s for 100,000
  vectors, with exact search in the meantime.

### Turning it on

Set `"search_algorithm": "hnsw"` in `/etc/vecdb/server_config.json` and restart. If you need
more accuracy, raise `hnsw_ef_search` from 64 to, say, 128.

---

## 7. Step 5: the RAG API

Design: `docs/superpowers/specs/2026-12-23-rag-api-design.md`. The full reference is in
`Readme.md`.

Until here VecDB stored and searched well, but a RAG app could not use it alone.

### 7.1 Results carry their text

A search used to return each result's full vector: 768 numbers that nobody reads. It left
out the text, which is the one thing you need. Now it is the other way round:

```json
[{"id": "handbook#1", "score": 0.83,
  "meta": {"source": "handbook.pdf", "text": "Refunds take 5 days."}}]
```

Ask for `"include_values": true` if you do want the vectors. In the CLI, `GETK` no longer
fills your screen with thousands of numbers.

### 7.2 Filters

```json
{"query": [...], "k": 5, "filter": {"user": "42", "source": "handbook.pdf"}}
```

Only vectors with **all** these labels, with exactly these values, are considered.

*How it works* (`server/storage/meta.go`): VecDB keeps a list for every label, like the index
of a book: `source = handbook.pdf → chunks 1, 2, 3…`. A search takes the shortest list that
fits the filter, checks the other conditions on it, and compares the question with only those
vectors. So a filtered search is always exact, with HNSW too.

Values over 256 bytes, such as the text itself, are left out of the lists to save memory. You
can still filter by them; it is just slower.

*Why not search first and filter after?* If you take the 10 best and then remove other users'
chunks, you may be left with none, even though that user has good ones.

### 7.3 Many vectors in one request

`POST /insert/docs/batch` stores a whole document in one go. It is **all or nothing**: if one
vector is wrong, none is stored, and the error names it.

*Why it is so much faster:* the slow part is waiting for the disk, about 4 ms. One request
with 1,000 vectors waits once. A thousand requests wait a thousand times. The whole batch is
one line in the diary, and that is also what makes it all or nothing: a line is either
complete or cut off.

### 7.4 Deleting a document

`POST /delete/docs` with `{"filter": {"source": "handbook.pdf"}}` removes every chunk of it in
one step. An **empty** filter is refused. It would match everything, and it is almost always
a bug in the calling program.

### 7.5 Tables

`GET /tables` lists them. `DELETE /tables/docs` removes one with its files.

A deletion has to be safe against a crash halfway. VecDB first *renames* the folder, which
happens in one instant, and then deletes it. After a crash there is either the full table or
a folder with the marked name, which the next start clears away.

### 7.6 Clear errors

Every error is `{"error": "..."}`. A table that does not exist used to return `null`, and a
question of the wrong size used to return `[]`. Both looked like "nothing found". Now they say
what is wrong.

**Unknown fields are refused.** If you type `filters` instead of `filter`, ignoring the typing
mistake would search *everyone's* data.

**Internal problems stay internal.** The caller sees "internal error, see the server log" and
not the paths of your files.

### 7.7 Safety

- **Only your own machine can connect by default.** There is no login yet, and one request can
  now delete a table. `http_host` in the config opens it up.
- **Requests must say that they are JSON.** Otherwise any web page you visit could quietly send
  commands to the VecDB on your computer. With this rule the browser has to ask VecDB first,
  and VecDB does not agree.
- **Clean stop.** On Ctrl+C the server finishes open requests, for up to 10 seconds.

### 7.8 Problems found while testing this step

- **A new table was not indexed until its first search.** The first question then had to load
  the whole table (0.2 s for 100,000 vectors), and the HNSW graph only started being built at
  that moment. Now the first insert starts it.
- **`make install` replaced your configuration** with the default one every time. It now keeps
  existing files.
- **`make test` never worked** from the main folder. It does now.
- **Very large numbers in a vector** could make LSH search fail, because their squares did not
  fit. Fixed.

### 7.9 A real example

`examples/rag/rag.py` indexes your text files and answers questions about them, with
everything on your machine:

```bash
cd examples/rag
python3 rag.py index ../../docs
python3 rag.py ask "What happens to an unfinished write after a crash?"
```

```
[1] 0.786  superpowers/specs/2026-12-23-wal-storage-design.md#9  ### Startup and recovery ...

An unfinished write is handled by cutting off the incomplete record, logging a warning, and
continuing operations [1]. The damaged bytes from this truncated write are saved next to the
log file [1]. ...
```

That answer is right. Asked for the capital of France, it said that the documents do not
contain it, which is also right.

---

## 8. How a request travels through the code

A search with a filter:

```
your app
  │  POST /search/docs
  ▼
server/api/server.go      reads the JSON, refuses unknown fields
  ▼
server/db/ops.go          checks k and the vector's size
  ▼
server/storage            finds the IDs that match the filter (meta.go)
  ▼
server/search             compares the question with those vectors (block.go)
  ▼
server/db/ops.go          adds the text and metadata
  ▼
your app
```

An insert:

```
server/api  →  server/db (checks every vector)
            →  server/storage: 1. write one record to the log
                               2. wait for the disk
                               3. change the table, the label lists and the search index
            →  "inserted"
```

The order matters. If step 2 fails, step 3 never happens, so a search can never show
something that would be gone after a restart.

The CLI goes through the same `server/db` code, by way of `server/tcp`.

---

## 9. What you must know when upgrading

1. **Install and restart.** Run `make install`, stop the running `vecdb`, and start it again.
2. **Search replies look different.** `ID`, `Score` and `Values` are now `id`, `score` and
   `values`, and `values` is only there if you ask. Programs that read the old names must be
   changed.
3. **Other machines can no longer connect** until you set `"http_host": "0.0.0.0"`. Do that
   only on a network you trust.
4. **Missing tables and wrong sizes are errors now** (404 and 400).
5. **Requests need `Content-Type: application/json`,** and extra fields are refused.
6. **`k` can be at most 1,000.**
7. **Metadata values must be strings:** `"page": "3"`, not `"page": 3`.
8. **Your data needs no change.** The files on disk have the same format as in step 2, and
   older JSON tables are imported.
9. **The Postman collection** that the README used to link describes the old replies. The
   README now has the reference itself.

---

## 10. All measurements

On your Mac, with vectors of 768 numbers. "Median" means that half of the requests were
faster.

### Through the server, 100,000 vectors with text, HNSW

| Search | Clients | Median | Slowest 1% start at | Per second |
|---|---|---|---|---|
| No filter | 1 | 0.50 ms | 0.61 ms | 1,972 |
| No filter | 8 | 0.72 ms | 1.26 ms | 10,480 |
| No filter | 32 | 2.28 ms | 11.32 ms | 11,012 |
| No filter, with vectors in the reply | 1 | 0.80 ms | 0.91 ms | 1,249 |
| One document (100 vectors) | 1 | 0.14 ms | 0.17 ms | 7,055 |
| Two conditions (1,000 match both) | 1 | 0.47 ms | 0.55 ms | 2,119 |
| A tenth of the table | 1 | 2.18 ms | 2.83 ms | 447 |
| A filter that matches everything | 1 | 9.84 ms | 12.27 ms | 100 |

| Other | |
|---|---|
| Batch insert, 1,000 per request, 1 client | 8,300–9,400 vectors per second |
| The same with 4 clients | 12,000–23,000 vectors per second |
| Deleting one document of 100 chunks | 6 ms |
| Deleting a table of 100,000 | 12 ms |
| Start until it answers, with 100,000 stored | 0.4 s |
| Memory | 1.7 GB |

Do not compare these with the server times measured for step 4 (1.7 ms for one client). A
faster test program was used this time, so part of the difference is the test program. The
fair comparison is in the table above: leaving the vectors out took a search from 0.80 ms to
0.50 ms.

### Accuracy of HNSW

How many of the true 10 best results it finds:

| Data | Effort 64 (default) | 128 | 200 or more |
|---|---|---|---|
| **Real text**, 8,000 passages from Go's source code | **99.3%** | 99.8% | 100% |
| Artificial, shaped like text, 100,000 | 99.8% | | |
| Artificial and harder, 30,000 | about 94% | about 98.5% | about 100% |
| The same harder kind, 100,000 | 85.5% | | |
| Pure noise, 30,000 | 17% | | |

"Effort" is `hnsw_ef_search`. The lesson: accuracy depends on your data, and it drops slowly as
a table grows. Text embeddings do well. If you doubt it, compare some searches with
`"search_algorithm": "exact"`, or raise the effort. Exact and filtered searches always find
100%.

---

## 11. How it was tested

- **Forced kills.** A test starts a second VecDB process, lets it write, and kills it at a
  random moment, again and again. After each restart everything confirmed must be there. In
  the last run, 1,404 single writes survived 15 kills, and all 559 documents checked over 12
  kills were either complete or absent, never half there.
- **Random actions against a simple model.** Hundreds of random inserts, updates, deletes and
  restarts, each compared with a slow but obviously correct version of the same thing. This is
  done for filters with exact, HNSW and LSH.
- **Everything at once.** Inserts, deletes, searches and dropped tables run in parallel under
  Go's race detector, which reports any unsafe access to memory. It found none.
- **Every error** in the design has a test, and each reply is checked to be an error object.
- **A real server** was loaded with 100,000 vectors, killed during batch inserts, restarted,
  and checked: the number of vectors was right, the last batch was complete, and a deleted
  document had not come back.
- **Real text,** through the example.

Run the tests yourself:

```bash
make test
```

**Not tested:** pulling the power plug (a kill stops the program, not the disk), running for
days, tables of a million vectors or more, and heavy use on Linux. For Linux it was only
checked that the server builds.

---

## 12. What is still missing

In order of importance for real use:

1. **A login (API keys) and encryption (TLS).** Until then, keep VecDB on one machine or behind
   something that checks logins. This is the one real blocker for using it over a network.
2. **Easy deployment:** a Docker image, a service that restarts it, and automatic tests on
   GitHub.
3. **Backup while running.** Today you stop the server and copy the data folder.
4. **Replacing a document in one step.** It is now a delete followed by an insert, and
   searches in between do not find it.
5. **Richer filters,** such as "one of these" or "newer than".
6. **Saving the HNSW graph,** so that it is not built again after every start.
7. **Everything must fit in memory.** 100,000 chunks take about 1.7 GB with HNSW.

---

## 13. Every file, and why it changed

### Server

| File | What it does now |
|---|---|
| `server/main.go` | Starts everything; stops cleanly |
| `server/config/config.go` | Settings, with the new `http_host`, `max_body_mb` and `hnsw_*` |
| `server/api/server.go` | All HTTP routes, and one place that turns errors into replies |
| `server/tcp/handlers.go` | The CLI's commands |
| `server/db/ops.go` | Insert, search, delete and drop, with their checks. HTTP and the CLI share it |
| `server/db/search.go` | Chooses the search algorithm |
| `server/storage/storage.go` | The list of tables and the functions others call |
| `server/storage/table.go` | One table: its locks, its data, its snapshots |
| `server/storage/log.go` | The diary |
| `server/storage/record.go` | How one record looks on disk, and how damage is recognised |
| `server/storage/load.go` | Starting up: lock, clean up, import JSON, load |
| `server/storage/meta.go` | The label lists for filters |
| `server/storage/drop.go` | Deleting a table |
| `server/search/block.go` | Vectors side by side in memory, and the fast comparison |
| `server/search/topk.go` | Remembers the best `k` |
| `server/search/exact.go` | Exact search |
| `server/search/graph.go` | The HNSW graph itself |
| `server/search/hnsw.go` | Builds and replaces graphs in the background |
| `server/search/lsh.go` | The older LSH search, repaired |
| `server/search/brute.go` | The simple, slow search, used in special cases and to check the others |
| `server/utils/distance.go` | Cosine similarity, now safe for very large numbers |

Files ending in `_test.go` hold the tests of the file or topic they are named after.

### Everything else

| File | What changed |
|---|---|
| `cli/main.go` | Rebuilt, see [step 1](#in-the-cli) |
| `Makefile` | `make test` works; `make install` keeps your settings |
| `Readme.md` | Storage, search settings and the HTTP reference |
| `examples/rag/` | The working RAG example |
| `docs/superpowers/specs/` | The designs: what was decided and why |
| `docs/superpowers/plans/` | The build plans |
