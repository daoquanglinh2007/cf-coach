# CF Coach — Training data

This file records what is in the database and how it got there, so Phase 2 can
trust (and question) the numbers. Numbers below are from **2026-12-26**, after
the T1.11 collection run. The numbers from T2.1 to T2.3 are from
**2026-12-28**, on the same data.

## Summary

Each row of `attempts` is one (user, problem) pair where the user submitted at
least once, with a `solved` label and the time of the first submission:
1,043,443 rows from 1,973 users on 11,612 problems, from 2010 to December 2026,
but 72% of them are from 2024–2026. The users were sampled by rating band
(about 250 per band), so the data does not represent Codeforces as a whole,
strong users try many more problems than weak ones (the top 10% of users have
43% of the rows), and 95.1% of attempts are solved. The `solved` label is very
high and changes slowly with difficulty (0.95 at a rating gap of 0, while Elo
and the first-submission rate are both about 0.5), because people choose
problems they can solve and resubmit until they pass, so the label must be
chosen carefully, and user ratings must be taken from the time of the attempt
(using today's rating is a leak).

Exploration notebook: [`ml/notebooks/01_explore.ipynb`](../ml/notebooks/01_explore.ipynb).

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

Other possible labels (we chose "solved within 7 days" in T2.2, see below):

| label | share of attempts |
|---|---|
| `solved` (an OK at any time before the sync) | 0.951 |
| solved within 7 days of the first submission | 0.938 |
| solved within 1 day | 0.929 |
| solved on the first submission | 0.583 |

## Label and split (T2.2)

**Label.** `y = 1` if the user solved the problem within 7 days of their first
submission (`solved_at - first_attempted_at <= 7 days`), otherwise 0. The rate
is 0.938. We did not use `solved` (an OK at any time) because its label is
never final: an old attempt can still become solved, so no split by time can
be fully honest. Code: `ml/src/cfcoach_ml/labels.py`.

**Split.** By the date of `first_attempted_at`, never at random. The dates are
fixed in `ml/src/cfcoach_ml/split.py` (found from the 80% and 90% quantiles on
2026-12-28) so that every model is tested on the same rows.

| part | first_attempted_at (UTC) | rows | share | y rate | users |
|---|---|---|---|---|---|
| train | before 2026-06-15 | 827,453 | 81.1% | 0.933 | 1,604 |
| val | 2026-06-22 to 2026-09-30 | 98,466 | 9.6% | 0.955 | 1,541 |
| test | 2026-10-07 to 2026-12-18 07:00 | 94,989 | 9.3% | 0.955 | 1,911 |

- 22,534 rows (2.2%) are not in any part. Their 7-day label window crosses into
  the next part, or ends after the earliest last sync (2026-12-25 07:00 UTC),
  so their label would use future data or is not known yet. They are still
  used as history for features.
- The label rate is higher in val and test than in train, so a model fitted
  on train will be a little too pessimistic. Calibration (T2.6) is fitted on
  val.
- 55% of test rows are on problems with no row in train (new contests), and
  19% come from users with no row in train. The model must work from the
  problem's rating and tags, not from its ID.

## Features (T2.3)

`ml/src/cfcoach_ml/features.py` adds 9 columns to each attempt. Each column
uses only events **before** the attempt's `first_attempted_at`: earlier
attempts, solves with `solved_at` before it, and rating changes before it. An
event at exactly the same time does not count.

| feature | meaning | missing | val AUC alone |
|---|---|---|---|
| `user_rating` | rating after the user's last rated contest | 3.9% (no contest yet) | 0.553 |
| `n_contests` | number of rated contests so far | — | 0.531 |
| `problem_rating` | the problem's rating | 3.3% (no rating) | 0.627 |
| `gap` | `problem_rating - user_rating` | 7.1% | 0.693 |
| `days_since_solve` | days since the user's last solve | 0.2% | 0.551 |
| `special` | the problem has the `*special` tag | — | 0.504 |
| `tag_n` | mean number of the user's attempts in the problem's tags | — | 0.584 |
| `tag_rate` | mean smoothed solve rate in the problem's tags, `(solves + 1) / (attempts + 2)` | — | 0.671 |
| `tag_rate_min` | the same rate, in the user's weakest tag of the problem | — | 0.670 |

- Features are computed on all attempts, then split, so val and test rows keep
  the history from earlier parts (and from the gap rows).
- A pytest cuts the data at two times (later attempts deleted, later solves
  and contests hidden) and checks that no feature changes. The two times are
  chosen so that something happens at exactly that time: a first-try solve,
  and a rating change in the same second as an attempt.
- Not used, because they contain the future: `users.rating` (today's rating),
  `problems.solved_count` (today's count), `attempts.n_submissions` (it counts
  later submissions too), and `attempts.solved` without its time.
- Known problem: Codeforces gives `problem_rating` after the contest, so
  attempts made during the contest see a rating that did not exist yet. We
  keep it because the coach only recommends problems that already have a
  rating.

## Problem statements (T2.10)

`problems.statement` comes from the Hugging Face dataset
[open-r1/codeforces](https://huggingface.co/datasets/open-r1/codeforces)
(default config, `train` + `test`, 10,024 problems up to contest 2067), by the
Open R1 team at Hugging Face, license
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). We use the
`description`, `input_format`, `output_format` and `interaction_format`
columns, joined into one text with "Input" / "Output" / "Interaction" titles.

| | problems | with a statement |
|---|---|---|
| all | 11,637 | 9,998 (85.9%) |
| contests up to 2067 | 10,183 | 98.2% |
| contests after 2067 | 1,454 | 0% |
| attempts (by their problem) | — | 67.6% |

- Matched by id (`2046/A` → `2046A`) and by the dataset's `aliases` (the same
  problem in a parallel Div. 1 / Div. 2 round). Aliases add 238 matches.
- Not matched: 42 problems with no `description` in the dataset (mostly April
  Fools rounds, where the statement is a picture), contests that the dataset
  doesn't have (for example 2052, 1938, 1089/1090, 802), and every contest
  after 2067.
- Only real statements are stored. For the others `statement` is `NULL`, and
  T2.11 embeds "name. Tags: …. Rating: …." instead (`problem_text()`).
  Because users practise recent problems, about a third of attempts are on
  problems with only this fallback text.
- Code: `ml/src/cfcoach_ml/statements.py`. Run
  `python -m cfcoach_ml.statements` from `ml/`. It downloads only these 6
  columns (about 8 MB, not the 2.76 GB with test cases) and can be run again.

## Embeddings (T2.11)

`problems.embedding` is `all-MiniLM-L6-v2` (sentence-transformers, 384
numbers, normalized) of `problem_text()`: the statement when there is one
(9,998 problems), else "name. Tags: …. Rating: …." (1,639 problems). The model
reads only the first 256 tokens, so mostly the legend. HNSW index with
`vector_cosine_ops` (migration `00004`); queries use `<=>` (cosine distance).

Checked with the 5 nearest neighbours of 5 problems:

- 20C Dijkstra?: very good, all shortest paths / graphs (distance 0.18–0.31).
- 4A Watermelon: the same story (fruit, candies, sharing), not the same idea.
- 1A Theatre Square, 1324D Pair of Topics: some shared words, not the same
  technique (distance 0.43–0.50).
- 2276A Perfect Sandwiches (fallback text only): only other fallback problems.

Known issues:

- Problems with a statement and problems with only the fallback text form two
  separate groups: 99.9% of the 5 nearest neighbours are of the same kind. So
  similar problems for a recent problem are always recent problems.
- 428 pairs are almost the same vector (distance < 0.01): easy/hard versions
  with the same legend (1015E1 / 1015E2) and problems reused in another
  contest (1077A / 1532B).
- Code: `ml/src/cfcoach_ml/embed.py`, run `python -m cfcoach_ml.embed` from
  `ml/` (about 12 minutes on a laptop CPU). It can be run again.

## Exploration (T2.1)

Loaded with `ml/src/cfcoach_ml/db.py` (one function per table). The plots and
all numbers below are in the notebook.

### Solve rate vs. rating gap

The gap is the problem rating minus the user's rating **at the time of the
attempt** (the `new_rating` of the user's last rated contest before the first
submission, found with `pd.merge_asof`). 968,962 attempts have both ratings;
74,480 are left out (3.27% are on unrated problems, 3.93% happen before the
user's first rated contest).

| gap | `solved` | solved on first submission | Elo | attempts |
|---|---|---|---|---|
| ≤ −1000 | 0.991 | 0.818 | 0.997 | 132,741 |
| −500 | 0.979 | 0.671 | 0.947 | 47,472 |
| 0 | 0.949 | 0.506 | 0.500 | 73,025 |
| +500 | 0.886 | 0.381 | 0.053 | 26,877 |
| ≥ +1000 | 0.848 | 0.328 | 0.003 | 19,087 |

- The `solved` curve is almost flat and never falls below 0.84. The
  first-submission curve is much closer to Elo (0.506 at gap 0).
- Most attempts are on problems below the user's level: 62.7% have a gap below
  0, the median gap is −182, and only 16.8% are more than 300 above.
- With today's rating (`users.rating`) instead, the median gap is −448 and the
  solve rate is lower in every bin. Users are usually stronger now than when
  they tried the problem, so today's rating must not be used as a feature.
- Only 15.6% of attempts are in the Elo range 0.4–0.7.

### Attempts per user

- From 1 to 11,310 per user; median 252 (p10 26, p90 1,344, p99 3,613).
- The top 100 users (5%) have 28.6% of all attempts; the top 10% have 43.3%.
- Stronger users try many more problems: the median is 30 at <1000, 519 at
  2000 and 2,353 at 3000+.

| band | share of users | share of attempts |
|---|---|---|
| <1000 | 12.4% | 2.0% |
| 2000 | 12.7% | 18.8% |
| 2200+ | 11.3% | 27.5% |

### Tags

- 38 tags, 2.87 per problem on average; 183 problems have no tags.
- Most common in the problem set: greedy (3,658), math (3,581), implementation
  (3,097), dp (2,591), constructive algorithms (2,177).
- In practice, tags of easier problems move up (number theory 13th → 10th,
  strings 15th → 12th, games 23rd → 18th) and tags of harder problems move down
  (dp 4th → 5th, trees 12th → 16th).
- Lowest solve rates: *special (0.83), meet-in-the-middle (0.90), interactive
  (0.91), fft (0.92). Tags on harder problems have lower solve rates
  (correlation −0.35 with the median problem rating).

## Known issues

- **Submissions still being judged are frozen.** A submission stored with
  verdict `TESTING` (or NULL) is never updated: the next sync stops at the
  newest stored ID and `InsertSubmissions` uses `ON CONFLICT (id) DO NOTHING`.
  Its attempt stays unsolved. 1 row affected (submission 403631604).
  `db.load_attempts()` leaves out every attempt with such a submission, so the
  training data has 1,043,442 attempts.
  Check with:
  ```sql
  SELECT count(*) FROM submissions
  WHERE verdict IS NULL OR verdict IN ('TESTING', 'SUBMITTED');
  ```
- **Snapshot, not live.** `users.rating` and `problems.solved_count` are as of
  sync time. Both include information from after most attempts, so neither may
  be a model feature. `db.py` does not load `solved_count`.
- **New accounts look weaker than they are.** Every user's first contest has
  `old_rating = 0`, and since 2020 the displayed rating of a new account starts
  low and grows over the first 6 contests (median `new_rating` after contests
  1–7: 421, 721, 947, 1079, 1170, 1211, 1229). 9.1% of attempts happen before
  the user's 6th contest, and 721 of the 1,973 users had their first contest in
  2026. For these attempts the gap is too big, and their solve rate at a
  positive gap is higher than for other users (0.917 vs. 0.880 at +500). T2.3
  adds the number of contests so far as a feature (`n_contests`), so the model
  can learn this.
- **`solved` has no time limit.** 2.4% of solved attempts were solved more than
  a day after the first submission, and 2.6% of attempts were solved only after
  the user played another rated contest. Old attempts have had more time to be
  solved than new ones. See the label table above.
- **`*special` is not a topic.** It marks unusual rounds (for example, April
  Fools) and has the lowest solve rate of all tags. In T2.3 it is a flag
  (`special`) and is not used in the tag features.
- **Gym and missing problems are not in the data.** The 416,796
  `unknown_problem` rows (see above) never became attempts. The share is higher
  for stronger users (3% of submissions at <1000, 18–28% from 1800 up), so
  strong users' practice is under-counted more.