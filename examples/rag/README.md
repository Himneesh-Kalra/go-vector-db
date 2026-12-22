# RAG example

Answers questions about your own text files. [Ollama](https://ollama.com) makes the
embeddings and writes the answer; VecDB stores the chunks and finds the right ones.
Everything runs on your machine, and Python needs no extra packages.

```bash
ollama pull nomic-embed-text      # once: makes the embeddings
ollama pull qwen3.5:4b            # once: writes the answers
vecdb                             # in another terminal

python3 rag.py index ../../docs
python3 rag.py ask "What happens to an unfinished write after a crash?"
```

Useful options of `ask`: `-k 8` uses more chunks, `--source <file>` searches one file, and
`--no-answer` only shows the chunks. `--table <name>` goes before the command.

* Running `index` again replaces the chunks of each file. While a file is being replaced,
  searches briefly do not find it.
* Chunks of a file that you deleted from the folder stay in the table. Remove them with
  `POST /delete/rag_example` and `{"filter": {"source": "<file>"}}`.
* Other models or addresses: set `EMBED_MODEL`, `CHAT_MODEL`, `OLLAMA_URL` or `VECDB_URL`.
  Use one embedding model per table. For a model other than `nomic-embed-text`, set
  `DOCUMENT_PREFIX` and `QUERY_PREFIX` to what its documentation asks for, or to `""`.
