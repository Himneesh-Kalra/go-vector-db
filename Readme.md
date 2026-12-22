

# VecDB

VecDB is a lightweight, high-performance vector database built with Go, designed for efficient similarity search over high-dimensional data. It offers exact nearest neighbor search, which compares a query with every vector using all processor cores, and approximate search with an HNSW graph or with locality-sensitive hashing (LSH).

VecDB offers:

* Support for inserting, querying, and deleting vectors via both HTTP and CLI interfaces
* An HTTP API made for RAG: search results with text and metadata, metadata filters, batch insert, and delete by document. See the [working example](examples/rag/README.md)
* Configurable search algorithm (exact, HNSW or LSH)
* Customizable data storage directories and server ports
* Interactive CLI with TCP communication

VecDB is suitable for a variety of use cases, including recommendation systems, anomaly detection, and semantic search.
## Index

* [Setting Up VecDB](#setting-up-vecdb)

  * [Prerequisites](#prerequisites)
  * [Installation](#installation)

    * [Clone the Repository](#1-clone-the-repository)
    * [Clean Existing Binaries](#2-clean-existing-binaries-if-present)
    * [Build the Project](#3-build-the-project)
* [Running VecDB Locally](#running-vecdb-locally)

  * [Start the Server](#start-the-server)
  * [Start the CLI](#start-the-cli)
* [Configuration](#configuration)

  * [server\_config.json](#server_configjson)
  * [cli\_config.json](#cli_configjson)
  * [Editing Configuration](#editing-configuration)
* [How Data Is Stored](#how-data-is-stored)
* [Example Usage (via CLI)](#example-usage-via-cli)

  * [PING](#1-ping)
  * [INSERT](#2-insert)
  * [GETK](#3-getk)
  * [GETALL](#4-getall)
  * [DELETE](#5-delete)
  * [EXIT](#6-exit)
* [API Reference](#api-reference)

  * [Insert](#insert)
  * [Search](#search)
  * [Delete](#delete)
  * [Errors](#errors)

# Setting Up VecDB

This guide provides comprehensive instructions for setting up **VecDB** (Go Vector Database) on a Linux or WSL environment.

---

## Prerequisites

Ensure your system meets the following requirements:

* **Go v1.22.2 or later**
  Download and install from [golang.org/dl](https://golang.org/dl/)

* **Linux Environment**

  * Native Linux (Debian/Ubuntu recommended)
  * Or **WSL2** with Ubuntu on Windows

* **Git**
  Install Git using the following command:

  ```bash
  sudo apt update && sudo apt install git -y
  ```



## Installation

### 1. Clone the Repository

```bash
git clone https://github.com/Himneesh-Kalra/go-vector-db.git
cd go-vector-db
```

---

### 2. Clean Existing Binaries (if present)

```bash
make clean
```

---

### 3. Build the Project

#### Option A: Using the Build Script

```bash
sudo su
chmod +x ./build.sh
./build.sh
```

#### Option B: Using the Makefile

```bash
make
make install
```

`make install` keeps configuration files that already exist.

Upon successful installation, the `vecdb` commands will be accessible globally from the terminal.

## Running VecDB Locally

### Start the Server

```bash
vecdb
```

When the server starts, two ports are exposed:

* **HTTP Port** – for interacting with the database via HTTP requests
* **TCP Port** – for interacting through the command-line interface (CLI)

---

### Start the CLI

```bash
vecdb-cli
```



## Configuration

VecDB utilizes JSON-based configuration files for both the server and the CLI. These files are located at:

```
/etc/vecdb/server_config.json
/etc/vecdb/cli_config.json
```

### server\_config.json

This file contains configuration settings for the server. Example structure:

```json
{
  "http_host": "127.0.0.1",
  "server_port": 6924,
  "max_body_mb": 64,
  "data_dir": "/var/lib/vecdb/data",
  "search_algorithm": "exact",
  "lsh_k": 6,
  "lsh_l": 5,
  "tcp_addr": "127.0.0.1:6925"
}
```

* `http_host` is the address HTTP listens on. The default accepts connections from this machine only. **VecDB has no login yet**, so anyone who can reach the server can read and delete everything. Use `"0.0.0.0"` to accept other machines only on a network you trust, or put a proxy that checks logins in front.
* `max_body_mb` is the largest HTTP request accepted.
* `search_algorithm` can be set to:
  * `exact` (default): always returns the true nearest vectors. Search time grows with table size. `brute` means the same.
  * `hnsw`: approximate, for large tables or many simultaneous searches. Tables under 20,000 vectors are still searched exactly. The graph is built in the background after a start; until it is ready, searches are exact.
  * `lsh`: approximate, using `lsh_k` and `lsh_l`. It can miss many of the nearest vectors.

HNSW can be tuned with these optional keys. Raising one improves accuracy at the cost named.

| Key | Default | Meaning | Cost |
| --- | --- | --- | --- |
| `hnsw_m` | 16 | Links per vector | Memory |
| `hnsw_ef_construction` | 200 | Candidates considered while inserting | Build time |
| `hnsw_ef_search` | 64 | Candidates considered while searching | Search time |

### cli\_config.json

This file configures client-side CLI behavior. Example structure:

```json
{
  "tcp_addr": "127.0.0.1:6925"
}
```

### Editing Configuration

To modify configuration settings:

1. Open the relevant file using a text editor with superuser privileges. For example:

   ```bash
   sudo nano /etc/vecdb/server_config.json
   sudo nano /etc/vecdb/cli_config.json
   ```
2. Make the necessary changes.
3. Save the file.
4. Restart the server or CLI (if needed) to apply changes.

## How Data Is Stored

Each table has its own folder under `data_dir`:

```
data_dir/tables/<table>/wal        every change since the last snapshot
data_dir/tables/<table>/snapshot   the whole table, rewritten when the log grows past 64 MB
```

* A write is synced to disk before it is confirmed, so confirmed writes survive a crash.
* An interrupted last write is removed at the next start, and its bytes are saved to `wal.cut`.
* If a table's files are damaged, that table is unavailable until they are repaired or moved. Other tables keep working.
* Only one server can use a `data_dir` at a time.
* To back up, stop the server and copy the whole `data_dir`.

**Upgrading from JSON files:** a `<table>.json` in `data_dir` is imported at the next start. The file is kept but no longer used. Deleting the table through the API renames the file to `<table>.json.dropped`.

## Example Usage (via CLI)

Below are common VecDB commands that can be used in the CLI to interact with the vector database:

### 1. PING

Use to verify the connection with the server:

```bash
PING
```

Expected response:

```
PONG
```

---

### 2. INSERT

Insert new vectors into a table:

```bash
INSERT table1 '{"id": "vector6", "values": [0.13, -0.26, 0.45, -0.37], "meta": {"source": "sensor_S19", "timestamp": "2025-05-08T21:09:05Z"}}'
```

```bash
INSERT table1 '{"id": "vector7", "values": [0.78, 0.12, -0.43, 0.55], "meta": {"source": "sensor_S22", "timestamp": "2025-05-09T10:15:30Z"}}'
```

* `table1` is the target table name.
* The JSON string includes `id`, `values`, and optional metadata.
* If the table does not exist, it creates a new table.

---

### 3. GETK

Retrieve the top K most similar vectors to a query vector:

```bash
GETK table1 3 '[0.94, 0.15, -0.19, 0.94]'
```

```bash
GETK table1 5 '[0.23, -0.88, 0.67, -0.44]'
```

* `3` and `5` specify the number of nearest vectors to return.
* The third argument is the query vector.
* Each result shows its `id`, `score` and `meta`. To get the vectors too, use the HTTP API.

---

### 4. GETALL

Fetch all stored vectors from a specific table:

```bash
GETALL table1
```

Returns a JSON array of all vectors in the specified table.

---

### 5. DELETE

Delete specific vectors from a table:

```bash
DELETE table1 vector6
```

```bash
DELETE table1 vector7
```

* `vector6` and `vector7` are the IDs of the vectors to be removed.

---

### 6. EXIT

Exit the CLI session:

```bash
EXIT
```

---

Each command is executed directly in the interactive `vecdb-cli` environment, and responses are returned immediately for confirmation or data retrieval. Ensure the TCP server is running and accessible before issuing CLI commands.



## API Reference

Requests and replies are JSON, and requests need the header `Content-Type: application/json`. Unknown fields are refused, so that a typing mistake cannot silently change what a request means.

| Request | What it does |
| --- | --- |
| `POST /insert/:table` | Stores one vector |
| `POST /insert/:table/batch` | Stores many vectors, all or none |
| `POST /search/:table` | Finds the most similar vectors |
| `POST /delete/:table` | Deletes many vectors, all or none |
| `DELETE /delete/:table/:id` | Deletes one vector |
| `GET /vectors/:table` | Returns a whole table |
| `GET /tables` | Lists the tables |
| `DELETE /tables/:table` | Deletes a table and its files |

### Insert

```bash
curl -H 'Content-Type: application/json' http://127.0.0.1:6924/insert/docs/batch -d '{"vectors": [
  {"id": "handbook#1", "values": [0.1, 0.9], "meta": {"source": "handbook.pdf", "text": "Refunds take 5 days."}},
  {"id": "handbook#2", "values": [0.8, 0.2], "meta": {"source": "handbook.pdf", "text": "We are open on Sundays."}}
]}'
# {"inserted":2}
```

* A table is created by its first insert. All its vectors must have the same size.
* An existing ID is replaced. `meta` is optional, and its values must be strings.
* One request is much faster than many: every request waits once for the disk.

### Search

```bash
curl -H 'Content-Type: application/json' http://127.0.0.1:6924/search/docs \
  -d '{"query": [0.2, 0.8], "k": 1, "filter": {"source": "handbook.pdf"}}'
# [{"id":"handbook#1","score":0.991...,"meta":{"source":"handbook.pdf","text":"Refunds take 5 days."}}]
```

* `score` is the cosine similarity: 1 means the same direction, 0 unrelated.
* `filter` is optional. A result must have every key with exactly that value. Filtered searches are always exact.
* `k` is at most 1,000. Add `"include_values": true` to get the vectors as well.

### Delete

```bash
curl -H 'Content-Type: application/json' http://127.0.0.1:6924/delete/docs -d '{"filter": {"source": "handbook.pdf"}}'
# {"deleted":2}
```

Give either `filter` or `ids` (`{"ids": ["handbook#1"]}`). To update a document, delete it by its source and insert its new chunks.

### Errors

Every error is `{"error": "..."}` with one of these codes: `400` the request is wrong, `404` no such table or vector, `409` the table name differs from another only in case, `413` too large, `415` not JSON, `500` a problem on the server, with details in its log.
