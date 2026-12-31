# Performance

Measured on a laptop (Intel i7-10750H, 12 threads), Postgres 17 + pgvector
0.8.7 in Docker (default settings, shared_buffers 128 MB), the API and the
client on the same machine, one request at a time. Numbers are curl's
time_total for the whole HTTP call.

## Similar problems (T3.5) — 2026-12-31

`GET /api/problems/{id}/similar` (k = 5): one primary-key lookup + one HNSW
nearest-neighbour query over 11,637 vectors of 384 dims (index 22 MB).

| case | calls | p50 | p95 | p99 |
|---|---|---|---|---|
| 1900A, warm | 300 | 1.1 ms | 2.1 ms | 4.9 ms |
| 1900A, k = 20, warm | 300 | 1.3 ms | 2.1 ms | 2.9 ms |
| 300 random problems, warm | 300 | 1.1 ms | 1.8 ms | 5.0 ms |
| 300 random problems, first pass after a reboot | 300 | 3.2 ms | 9.1 ms | 21.5 ms |

The first pass is slower because the index pages are read from disk the
first time; after that the whole index fits in the buffer cache.

The query alone (EXPLAIN ANALYZE, 1900A): 2.0 ms with the HNSW index,
135–140 ms with a sequential scan (`SET enable_indexscan = off`), so the
index is about 70× faster. The first query after a reboot took 70.6 ms.
hnsw.ef_search is 40 (default), so one query returns at most 39 neighbours;
the API caps k at 20.
