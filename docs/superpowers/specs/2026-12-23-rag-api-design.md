# RAG API

Date: 2026-12-23. Status: approved.

## Why

A RAG app splits documents into chunks, turns them into vectors with an embedding model,
stores them, and later asks for the chunks closest to a question. VecDB now stores and
searches well, but an app cannot use it alone: search results leave out the text, there
is no way to search within one document or user, chunks can only be added one at a time
(about 250 per second), and removing a document means deleting every chunk by ID.

## Goals

- One search call returns everything a prompt needs: text, source and score.
- Searches can be limited by metadata.
- A document's chunks are added, or removed, in one call that fully succeeds or fails.
- Mistakes give a clear error instead of an empty result.

## Not in this step

Creating embeddings inside VecDB, splitting documents, keyword or hybrid search, filters
other than exact matches, tables created ahead of time with fixed settings, API keys and
TLS, replacing a document in a single step.

## Approaches considered

| Approach | Trade-off |
|---|---|
| **Extend the current routes** (chosen) | One API to learn and maintain; search replies change shape |
| New routes under `/v1`, old ones untouched | No breakage; two APIs to maintain for a project with no other users yet |
| A Python client library first | Pleasant for Python apps; still needs all of this underneath |

## The API

### Search: `POST /search/:table`

    {"query": [0.1, ...], "k": 5, "filter": {"source": "handbook.pdf"}}

    [{"id": "handbook-12", "score": 0.83,
      "meta": {"source": "handbook.pdf", "text": "Refunds are ..."}}]

- `filter` is optional. Every key must be present with exactly that value.
- Add `"include_values": true` to get the vectors as well.
- `k` can be at most 1,000.
- **Changed:** `ID`, `Score` and `Values` become `id`, `score` and `values`, and `values`
  is left out by default.

By convention a chunk's text goes in `meta.text`. VecDB does not treat it specially.

### Batch insert: `POST /insert/:table/batch`

    {"vectors": [{"id": "handbook-12", "values": [...], "meta": {...}}, ...]}
    -> {"inserted": 200}

All vectors are stored or none are. A vector with a missing ID or values, a wrong size, or
an ID that appears twice in the batch rejects the whole batch, and the error names it.
The largest accepted request grows from 4 MB to 64 MB (`max_body_mb`). 64 MB holds
roughly 6,000 vectors of 768 numbers.

### Delete many: `POST /delete/:table`

    {"filter": {"source": "handbook.pdf"}}    or    {"ids": ["a", "b/c"]}
    -> {"deleted": 212}

Exactly one of the two must be given, and an empty filter is refused rather than taken to
mean everything. The delete is all-or-nothing. `ids` also covers IDs that contain `/` or
spaces, which the existing one-vector route cannot delete.

To update a document: delete by its source, then insert its new chunks. For a moment in
between, searches do not find it.

### Tables: `GET /tables`, `DELETE /tables/:table`

    [{"name": "docs", "vectors": 10234, "dimension": 768}]

Deleting a table removes its files. If it was imported from `<table>.json`, that file is
renamed to `<table>.json.dropped`, because it would otherwise be imported again.

### Errors

All errors are `{"error": "..."}`.

| Case | Today | New |
|---|---|---|
| Search in a table that does not exist | 200, `null` | 404 |
| Query of the wrong size | 200, `[]` | 400, naming both sizes |
| Disk or internal failure | 500 with file paths | 500 with a general message; details go to the server log |

An imported table can hold several vector sizes; a query is refused only if it matches
none of them. An empty table accepts any size and returns `[]`.

### Commands and CLI

No new commands. `GETK` shows `id`, `score` and `meta` instead of vectors, so ten results
take about 60 lines instead of 3,900. It reports a missing table or wrong size as an error.

## How filtering works

Each table keeps an index from metadata key and value to the vectors that have them.
Values over 256 bytes, such as chunk text, are not indexed; a filter on one checks every
vector. The index is built at startup and changes together with the vectors. It costs
memory for each indexed value.

A filtered search finds the matching vectors through the index and compares the query
with exactly those, on several cores. So it always returns the true best matches, with
HNSW too. A filter that matches everything costs about twice as much as an exact search:
10 ms at 100,000 vectors, and in proportion beyond that.

Delete by filter uses the same index.

## Safety

These routes let anyone who can reach the server delete a whole table in one request, and
HTTP listens on every network interface without a login. Until there are API keys, the
server therefore listens on `127.0.0.1` only. A new `http_host` key opens it up:
`"0.0.0.0"` restores today's behaviour.

## Proof: a real pipeline

`examples/rag/rag.py`, with no Python packages to install, and a short README:

    python3 rag.py index ./docs      split, embed and batch-insert text files
    python3 rag.py ask "..."         show the best chunks, and an answer from a local model

It uses Ollama for the embeddings and the answer. It needs an embedding model, which the
user downloads once; only `qwen3.5:4b` is installed today, and that does not make
embeddings.

## How we will know it works

- Filtered results equal brute force over the matching vectors, for exact and HNSW, also
  after updates, deletes and restarts.
- A server killed during batch inserts and deletes by filter restarts with each batch
  either whole or absent.
- A dropped table stays gone after a restart, also one that came from JSON, and its name
  can be used again with another vector size. Writes racing with the drop never crash or
  bring it back.
- Batch insert through HTTP stores at least 5,000 vectors of 768 numbers per second.
- With HNSW at 100,000 vectors, a search through the server is faster than the 1.7 ms
  measured with vectors in the reply.
- The example answers questions about this project's own documents, and its results are
  checked by hand. This is the first test on real embeddings.
- Every row of the error table has a test. `go test -race ./...` passes.

## Left to the builder

How a filter reaches the search code, the metadata index's layout, and where the request
checks shared by HTTP and TCP live.
