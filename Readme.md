

# VecDB

VecDB is a lightweight, high-performance vector database built with Go, designed for efficient similarity search over high-dimensional data. It offers exact nearest neighbor search, which compares a query with every vector using all processor cores, and approximate search with an HNSW graph or with locality-sensitive hashing (LSH).

VecDB offers:

* Support for inserting, querying, and deleting vectors via both HTTP and CLI interfaces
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

# Setting Up VecDB

This guide provides comprehensive instructions for setting up **VecDB** (Go Vector Database) on a Linux or WSL environment.

---

## Prerequisites

Ensure your system meets the following requirements:

* **Go v1.20 or later**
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
  "server_port": 6924,
  "data_dir": "/var/lib/vecdb/data",
  "search_algorithm": "exact",
  "lsh_k": 6,
  "lsh_l": 5,
  "tcp_addr": "127.0.0.1:6925"
}
```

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

**Upgrading from JSON files:** a `<table>.json` in `data_dir` is imported at the next start. The file is kept but no longer used. If you later delete the table's folder, delete or move its JSON file too, or it will be imported again.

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

For users preferring to interact with VecDB through HTTP, a Postman documentation collection is available. This includes endpoints for insertion, retrieval, deletion, and vector search operations over HTTP.

Access the full API collection here:

**[VecDB API Postman Collection](https://documenter.getpostman.com/view/34567322/2sB2qgcxwR)**



