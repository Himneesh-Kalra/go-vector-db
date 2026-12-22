# Exact Search Implementation Plan (phase 1)

**Goal:** an exact search several times faster than brute force, used by default.

**Spec:** `docs/superpowers/specs/2026-12-23-hnsw-search-design.md`

## Constraints

No new dependencies. HTTP, TCP and CLI unchanged. Tests first. No commit until asked.

## Tasks

1. `search.ExactSearch` (`search/exact.go`, `search/block.go`, `search/topk.go`): implements
   `VectorSearch` and `IndexUpdater`, plus `Load(table string, vectors map[string]models.Vector)`.
   Tests: same results as `BruteSearch`; inserts, updates and deletes are seen; slots are
   reused; mixed sizes, zero vectors and oversized `k`; concurrent first searches.
2. `storage.TableNames() []string`, `db.UseExact()` (loads every table), `main.go` and the
   default config: `exact` is the default, `brute` means the same. README.
3. Prove it: 100,000 x 768 benchmark against brute force, and through the real server on a
   temporary folder and ports.

## Review focus

A rejected or failed write must not reach the block. A table emptied and refilled with
another vector size. Searches on one table while another is being loaded.
