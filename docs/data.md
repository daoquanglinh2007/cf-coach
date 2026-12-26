# CF Coach — Training data

This file records what is in the database and how it got there, so Phase 2 can
trust (and question) the numbers. Numbers below are from **2026-12-26**, after
the T1.11 collection run.

## Summary

*(T2.1 fills this in: describe the data in three sentences.)*

## How the sample was made (T1.11)

- **Source:** `user.ratedList?activeOnly=true&includeRetired=false`, fetched on
  2026-12-26 at 01:56 (UTC+7). `activeOnly` means "took part in a rated contest
  in the last month"; Codeforces has no other window. It returned 36,065 users.
- **Bands:** `<1000`, then 200-wide bands `1000, 1200, …, 2800`, then `3000+`
  (12 bands). See `bandOf` in `api/cmd/collect/sample.go`.
- **Per band:** up to `-per-band 250` handles, chosen by sorting the band's
  handles and shuffling them with `math/rand/v2` PCG, `-seed 1`. The same seed
  and the same ratedList give the same sample.
- **Enqueued:** 1,972 `sync_user` tasks on the `low` queue, each with task ID
  `collect:<handle>`. The bands from 2200 up had fewer than 250 active users,
  so all of them were taken.
- **Handle list:** `learning/collect-handles.txt` (1,972 lines, gitignored).
- **Run:** 01:56 → 06:42 (UTC+7), worker concurrency 2, one Codeforces call per
  ~2 s shared across workers. About 6 s per user.

**The sample is stratified, not representative.** Every band has about the same
number of users, while on Codeforces 49% of active users are below 1000 and only
13 are at 3000+. Any statistic over "all users" here is a statistic over this
sample, not over Codeforces. Re-weight by band if you need population numbers.

Active users per band in the ratedList vs. what was taken:

| band | active | taken |
|---|---|---|
| <1000 | 17,770 | 250 |
| 1000 | 6,796 | 250 |
| 1200 | 5,184 | 250 |
| 1400 | 3,433 | 250 |
| 1600 | 1,678 | 250 |
| 1800 | 661 | 250 |
| 2000 | 321 | 250 |
| 2200 | 120 | 120 |
| 2400 | 59 | 59 |
| 2600 | 19 | 19 |
| 2800 | 11 | 11 |
| 3000+ | 13 | 13 |

## Row counts

```sql
SELECT 'users' AS t, count(*) FROM users
UNION ALL SELECT 'problems', count(*) FROM problems
UNION ALL SELECT 'submissions', count(*) FROM submissions
UNION ALL SELECT 'attempts', count(*) FROM attempts
UNION ALL SELECT 'rating_history', count(*) FROM rating_history
UNION ALL SELECT 'sync_runs', count(*) FROM sync_runs;
```

| table | rows | notes |
|---|---|---|
| `users` | 1,973 | the 1,972 sampled users + `daoquanglinh2k7` |
| `problems` | 11,637 | 11,244 with a rating; contest IDs up to 2305 |
| `submissions` | 2,148,476 | 2010-02-25 → 2026-12-25 |
| `attempts` | 1,043,443 | 11,612 distinct problems; median 252 per user |
| `rating_history` | 85,105 | 2010-02-25 → 2026-12-24 |
| `sync_runs` | 2,001 | includes earlier test runs |

## Users per band (as stored)

```sql
SELECT CASE WHEN rating < 1000 THEN 0 WHEN rating >= 3000 THEN 3000
            ELSE rating / 200 * 200 END AS band,
       count(*)
FROM users WHERE handle <> 'daoquanglinh2k7'
GROUP BY 1 ORDER BY 1;
```

| band | users | avg submissions |
|---|---|---|
| <1000 | 245 | 153 |
| 1000 | 249 | 347 |
| 1200 | 250 | 542 |
| 1400 | 239 | 951 |
| 1600 | 267 | 1,179 |
| 1800 | 250 | 1,355 |
| 2000 | 250 | 1,661 |
| 2200 | 120 | 2,383 |
| 2400 | 59 | 2,040 |
| 2600 | 19 | 4,048 |
| 2800 | 11 | 3,788 |
| 3000+ | 13 | 5,121 |

These differ slightly from the "taken" column above because `users.rating` is
the rating at sync time, not at sampling time: a few users moved band in
between. Ratings range from 308 to 3429; no user has a NULL rating.

## Failures and rejected rows

```sql
SELECT status, error_code, count(*) FROM sync_runs GROUP BY 1, 2 ORDER BY 3 DESC;
```

| status | error_code | runs |
|---|---|---|
| COMPLETED | | 1,980 |
| FAILED | `codeforces_unavailable` | 15 |
| FAILED | `handle_not_found` | 3 |
| RUNNING | | 3 |

- The 15 `codeforces_unavailable` failures were all client timeouts on
  `user.info`, `user.rating` or `user.status` during the collection. asynq
  retried every one, and every one has a later `COMPLETED` run: **all 1,972
  sampled handles synced.**
- The 3 `handle_not_found` and 3 `RUNNING` rows are from manual tests on
  24–25 Dec (`zz_no_such_user_zz`, and a worker stopped mid-sync). The
  `RUNNING` rows will never finish; nothing marks them `abandoned` yet.

```sql
SELECT r.key AS reason, sum(r.value::int) AS rows
FROM sync_runs, jsonb_each_text(rejected) AS r
GROUP BY r.key ORDER BY 2 DESC;
```

| reason | rows |
|---|---|
| `unknown_problem` | 416,796 |

About 16% of fetched submissions were dropped because their problem is not in
`problems` (which comes from `problemset.problems`). The rejected IDs are not
stored, so the split is not measured. Most are probably gym contests (IDs
100000+, never in the problemset) and contests newer than the last
`refresh_problems`. No other quality rule (`duplicate_id`, `bad_id`,
`bad_verdict`, `bad_language`, `bad_time`) fired.

## Labels

```sql
SELECT avg(solved::int) FROM attempts;
```

**Overall solve rate: 0.951** (0.953 on rated problems only). It rises with
rating, from 0.929 at <1000 to 0.973 at 3000+. Checked against raw data: the
992,727 solved attempts equal the number of distinct (handle, problem) pairs
with an `OK` submission.

This is the baseline every Phase 2 model is judged against: always predicting
"solved" already gets 95% accuracy, so use log loss / AUC / calibration, not
accuracy.

## Known issues

- **Submissions still being judged are frozen.** A submission stored with
  verdict `TESTING` (or NULL) is never updated: the next sync stops at the
  newest stored ID and `InsertSubmissions` uses `ON CONFLICT (id) DO NOTHING`.
  Its attempt stays unsolved. 1 row affected (submission 403631604).
  Check with:
  ```sql
  SELECT count(*) FROM submissions
  WHERE verdict IS NULL OR verdict IN ('TESTING', 'SUBMITTED');
  ```
- **Snapshot, not live.** `users.rating` and `problems.solved_count` are as of
  sync time.
