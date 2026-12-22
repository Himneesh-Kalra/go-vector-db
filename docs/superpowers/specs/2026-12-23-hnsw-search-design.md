# Fast exact search and HNSW

Date: 2026-12-23. Status: approved.

## Why

Search is the part a RAG pipeline depends on most, and today it is wrong too often. In a
load test on synthetic, topic-grouped data (100,000 vectors, 768 dimensions), LSH with
the current settings (k=6, l=5) returned 40% of the true top 10. Brute force was exact
but took 75 ms. Building the LSH index on the first search also stalled searches on
other tables for 1.8 s.

## Goals

- An exact search that is several times faster than the current brute force.
- An HNSW index that stays fast as tables grow, with high recall.
- A confirmed insert is searchable at once. A deleted vector is never returned.
- Building an index never stops searches.

## Not in this step

Returning metadata, filtering, batch insert API, saving the graph to disk, vector
compression, SIMD, distance measures other than cosine. The HTTP API, TCP commands,
CLI and storage files do not change.

## Approaches considered

| Approach | Trade-off |
|---|---|
| Exact search only | Simple and always right; time grows with table size |
| Multiprobe LSH | Extends the current code; usually trails HNSW on both speed and recall |
| **Exact search, then HNSW** (chosen) | Most work; exact search serves small tables, covers vectors not yet in the graph, and is the yardstick for HNSW |

## Design

### Phase 1: exact search

**Vector block.** Each table keeps its vectors, scaled to length 1, side by side in
fixed-size chunks. Each vector has a slot number that never moves. Cosine similarity is
then a dot product.

This is a second copy of the values, because storage keeps the originals to return them.
At 100,000 vectors of 768 dimensions that is about 300 MB more memory.

**Scan.** Large tables are split across the processor cores; small ones are scanned on
one. Each part keeps only its best `k`, and the parts are merged.

A deleted or replaced vector's slot is marked dead and reused by a later insert. In a
table with a graph, the graph still walks through dead slots, so they are reclaimed only
when the graph is rebuilt.

### Phase 2: HNSW

A graph over the slots, in layers, per table. A new vector gets a random top layer,
finds its nearest neighbours and links to a varied selection of them. A search walks
from the top layer down and keeps a shortlist of `efSearch` candidates in the bottom one.

| Setting | Default | Config key |
|---|---|---|
| Links per vector (`M`), twice that in the bottom layer | 16 | `hnsw_m` |
| Shortlist while inserting | 200 | `hnsw_ef_construction` |
| Shortlist while searching (at least `k`) | 64 | `hnsw_ef_search` |

**Building happens in the background.** A write only adds the vector to the block and
queues its slot. Workers (half the cores) link queued slots into the graph. A search
looks at both: the graph, and an exact scan of the slots still queued. So inserts are
searchable at once, and the same mechanism covers startup, bulk loading and rebuilding.
Until the graph catches up, searches are closer to exact search in speed.

**Locking.** Each table's index has its own lock. A worker works out a vector's
neighbours while holding it for reading and takes it for writing only to attach the
links, so searches wait very little.

**Deletes and updates.** The graph cannot simply drop a node without breaking paths.
The node is marked dead: searches still pass through it but never return it. An update
marks the old node dead and adds a new one. When more than 20% of a table's slots are
dead, a fresh graph is built in the background and swapped in.

**Small tables** (under 20,000 vectors) get no graph. Exact search is fast enough there
and always right.

**Restart.** The graph is not saved. It is rebuilt after startup while exact search
answers queries. A rough estimate is one to two minutes for 100,000 vectors on one core;
this is not measured. Saving the graph is the next step if that proves too slow.

### Choosing the search

`search_algorithm` accepts `exact` (the new default), `hnsw` and `lsh`. `brute` becomes
another name for `exact`. An existing config that says `lsh` keeps using LSH until it is
changed.

### Edge cases

- A table imported with several vector sizes: the block holds the most common size. A
  query of another size is answered by scanning those vectors directly, as today.
- A zero vector scores 0.
- A search with `k` above the number of live vectors returns all of them.
- Results with equal scores may come in any order.

## How we will know it works

Measured on the same synthetic data as the load test, on this machine:

- Exact search returns the same results as the current brute force (scores within 1e-5).
- Exact search at 100,000 × 768 has a median under 10 ms through the server.
- HNSW returns at least 95% of the true top 10, with a median under 5 ms. If the
  default `efSearch` misses this, the default is raised and the cost reported.
- Recall stays at least 95% after 30% of vectors are deleted or replaced.
- A vector is found immediately after its insert is confirmed, and never after its
  delete is confirmed, including while the graph is building.
- The server answers searches as soon as it starts, and building one table's graph does
  not slow other tables' searches noticeably.
- `go test -race ./...` passes.

Synthetic data is only a stand-in. Recall on real embeddings is checked in the RAG step.

## Left to the builder

Package layout, chunk size, the neighbour selection details (following the HNSW paper's
heuristic), and the exact cut-over point between one core and several.
