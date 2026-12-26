# CF Coach — Phase 2 plan: the data and the model

What is in the database after T1.11, how Phase 2 turns it into a solve-probability
model, why the build guide picks these algorithms, and what to read. Numbers are
from the live database on **2026-12-26**. `docs/data.md` records how the sample
was collected; this file is about what to do with it.

---

## 1. What is in the database

Six tables. Three hold raw facts from Codeforces (`users`, `problems`,
`submissions`, `rating_history`), one is derived (`attempts`), and one is the
pipeline's own log (`sync_runs`).

### `users` — 1,973 rows

- 1,972 sampled handles plus `daoquanglinh2k7`. Columns: `handle`,
  `display_handle`, `rating`, `max_rating`, `last_synced_at`.
- **Stratified by band, not representative:** about 250 users per 200-point band
  up to 2000, then every active user above that (120, 59, 19, 11, 13). Rating
  quartiles: 1198 / 1602 / 1962 (10th–90th percentile: 927–2231). On real
  Codeforces, half the active users are below 1000.
- Everyone was **active in the last month** (`activeOnly=true`). Nobody in the
  sample quit — a survivorship bias: the model never sees users who gave up.
- `rating` is a **snapshot from 26 Dec**. Using it as a feature for a 2019
  attempt leaks the future (see §3).

### `problems` — 11,637 rows

- Every problem in `problemset.problems`, contests 1–2305. 11,244 (96.6%) have
  a rating, 800–3500 in steps of 100, median 1800.
- **Tags:** 38 distinct, 2.87 per problem on average, 183 problems with none.
  Very uneven: `greedy` 3,658, `math` 3,581, `implementation` 3,097, `dp` 2,591
  … down to `communication` 12, `schedules` 16. Tags are the only "content"
  signal until T2.10 adds statements.
- `solved_count` (0–764,256) is **today's** global count: it leaks the future
  and must not be a feature.
- `statement` and `embedding` are empty; T2.10 and T2.11 fill them.
- Gym problems are not here at all (they are not in the problemset).

### `submissions` — 2,148,476 rows

- 2010-02-25 → 2026-12-25. Raw judge history: `id`, `handle`, `problem_id`,
  `verdict`, `language`, `created_at`.
- Verdicts: OK 49.7%, WRONG_ANSWER 36.3%, TLE 6.7%, RE 2.8%, CE 2.1%,
  MLE 1.1%, the rest under 1%. 74 language strings, almost all C++.
- **Missing rows:** 417,430 submissions were rejected as `unknown_problem`
  (mostly gym). The share grows with rating: 3% of a <1000 user's submissions,
  about 20% for 2000+, 28% at 2800. Anything that counts "how much has this user
  practised" undercounts strong users.
- **1 frozen row:** submission 403631604 is stuck at `TESTING`. Exclude it.

### `attempts` — 1,043,443 rows (this is the training table)

- One row per (user, problem) pair the user ever submitted to:
  `first_attempted_at`, `solved`, `solved_at`, `n_submissions`. **One row is one
  training example.**
- **Label imbalance:** 95.1% are solved. Always guessing "solved" scores 95%
  accuracy, so accuracy is useless here (see §4).
- 60.5% have a single submission, and 58.3% were solved on the first try.
  `n_submissions`: median 1, 90th percentile 4, 99th percentile 12, max 736.
- Of the solved ones, 93.2% were solved within an hour of the first attempt;
  2.4% more than a day later.
- **Heavy tail per user:** attempts per user, 10th / 50th / 90th / 99th
  percentile = 26 / 252 / 1,344 / 3,635 (max 11,310). The top 100 users hold 29% of
  all rows, and the top 300 (15% of users) hold 55%.
- **Per problem:** median 47 attempts, max 909, across 11,612 distinct problems.
  3.3% of attempts are on unrated problems.
- **Strongly skewed to recent years**, because active users joined recently:
  2018 11k, 2020 36k, 2022 69k, 2024 159k, 2025 233k, 2026 358k. 2025–2026 alone
  hold 57% of all rows.
- 3.9% of attempts happened **before the user's first rated contest**: their
  rating at that moment is unknown (cold start).

### `rating_history` — 85,105 rows

- One row per (user, rated contest): `old_rating`, `new_rating`, `changed_at`,
  2010-02-25 → 2026-12-24.
- Every user has at least one row. Contests per user, 10th / 50th / 90th
  percentile = 4 / 24 / 109 (max 501). Rating change per contest: median +17,
  10th–90th percentile −69 to +144.
- This is the table that gives the **honest** user rating at any past time.

### `sync_runs` — 2,001 rows

- The pipeline's log (status, error code, `rejected` counts). Not used for
  training; useful for explaining the gaps above.

---

## 2. The prediction task

> For a user's **first attempt** on a problem, predict the probability they
> **eventually solve it**.

- **Input** — what we know at `first_attempted_at`: the user's rating then, the
  problem's rating and tags, and the user's history up to that moment.
- **Output** — `p_solve`, a number in [0, 1]. Phase 3 recommends problems with
  `p_solve` between 0.4 and 0.7 ("stretch but doable"), and the web page shows
  it as a percentage. So it must be a **calibrated** probability, not just a
  score that ranks well.

---

## 3. How the data becomes a model (the Phase 2 pipeline)

```
attempts + problems + rating_history
   │  T2.1  load into pandas, look at it
   ▼
time-ordered rows
   │  T2.2  split by date: oldest 80% train · next 10% validation · newest 10% test
   ▼
   │  T2.3  features computed only from data *before* each attempt
   ▼
feature table ──► T2.4  Baseline A: Elo formula     ┐
              ──► T2.4  Baseline B: logistic reg.   ├─► validation AUC + log loss
              ──► T2.5  PyTorch MLP                 ┘
                    │  T2.6  calibrate (temperature scaling)
                    │  T2.7  one test-set run, results in docs/eval.md
                    │  T2.8  (stretch) GRU over the user's last 50 attempts
                    ▼
                  T2.9  export to ONNX + meta.json → served from Python in Phase 3

problems ──► T2.10 statements from open-r1/codeforces
         ──► T2.11 MiniLM embeddings → problems.embedding + HNSW index
                    (used in Phase 3 for "similar problems")
```

### The split (T2.2)

With the current data, the 80% and 90% cut points fall on about
**2026-06-22** and **2026-10-07**. So:

- train = everything before late June 2026,
- validation = late June to early October 2026,
- test = early October to 25 December 2026.

Validation and test cover only a few months each because the data is so recent.

### The features (T2.3)

Every feature must be computable from rows strictly **before** the attempt:

| feature | from | leak to avoid |
|---|---|---|
| user rating at that moment | latest `rating_history` row before `first_attempted_at` (`merge_asof`) | `users.rating` is today's value |
| problem rating | `problems.rating` | (small leak, see §5) |
| rating difference | the two above | — |
| per-tag solve rate and attempt count for the problem's tags | an expanding window over the user's earlier attempts | counting the current attempt or later ones |
| days since the user's last solve | earlier `solved_at` values | a solve that happens after this attempt |
| tags themselves | `problems.tags` | — |

Left out on purpose: `problems.solved_count` (today's global count) and
`users.rating` / `max_rating` (snapshots).

**A subtle one:** a "previous solve" counts only if its `solved_at` is before
this attempt's `first_attempted_at`. A problem *attempted* earlier but *solved*
later must not count as solved yet.

---

## 4. The algorithms, and why each one

### Baseline A — the Elo formula (no training)

$$P(\text{solve}) = \frac{1}{1 + 10^{(r_\text{problem} - r_\text{user})/400}}$$

- **What it is:** the chess/Codeforces expected-score formula. Mathematically it
  is a logistic curve of the rating gap, i.e. the **Rasch model** (1-parameter
  Item Response Theory) with a fixed scale: the user has ability θ, the problem
  has difficulty b, and P = sigmoid(θ − b).
- **Why have it:** it uses only the two ratings and needs no training, so it is
  the "is the fancy model worth it at all?" bar.
- **Expected weakness:** a Codeforces problem rating means "50% chance to solve
  *during the contest*". In practice users pick problems they expect to solve,
  have unlimited time and can read the editorial, so the real solve rate at gap 0
  is far above 50%. Elo will rank attempts well but be badly calibrated.

### Baseline B — logistic regression (scikit-learn)

- **What it is:** a weighted sum of the features, passed through a sigmoid,
  fitted by minimizing log loss.
- **Why have it:** it is the honest strong baseline. It learns the right
  intercept (fixing Elo's calibration) and uses the history features. It's fast,
  convex (one best answer, no random seeds) and every weight can be read.
- **Weakness:** it is linear in its inputs. It can't learn "dp is hard *for this
  user* only when the problem is above 2000" unless you build that interaction by
  hand.

### Main model — PyTorch MLP with `nn.EmbeddingBag` for tags (T2.5)

- **What it is:** each tag gets a learned vector. `EmbeddingBag` averages (or
  sums) the vectors of the problem's tags into one, which handles "a problem has
  0 to 7 tags" without padding. That vector is concatenated with the normalized
  numeric features and passed through 2–3 fully connected layers to one logit.
  Trained with `BCEWithLogitsLoss` (sigmoid + log loss, numerically stable) and
  `AdamW`, with early stopping on validation AUC.
- **Why:** it can learn interactions between features that logistic regression
  can't, and it is the model Phase 3 serves through ONNX. The guide also picks it
  so you learn PyTorch end to end: `Dataset`, `DataLoader`, a training loop,
  seeds, export.

### Calibration — temperature scaling (T2.6)

- **What it is:** divide the logit by one number T, fitted on the validation set
  to minimize log loss. The ranking (AUC) doesn't change; the probabilities get
  more honest.
- **Why:** neural networks trained with early stopping are often over- or
  under-confident. `p_solve` is shown to users and drives the 0.4–0.7
  recommendation band, so "70%" must mean about 70%. Check it with a reliability
  plot (10 bins) and the expected calibration error (ECE).

### Stretch — GRU sequence model, in the style of Deep Knowledge Tracing (T2.8)

- **What it is:** instead of hand-built history features, feed the user's last
  50 attempts (problem, tags, rating, solved or not) into a recurrent network,
  and let it learn its own summary of "what this user knows".
- **Why it's a stretch:** the history features from T2.3 already capture most of
  this. DKT-style models often beat simple baselines on student data, but the
  gain over good hand-built features is usually small, and they are harder to
  train, serve and explain.

### Embeddings — `all-MiniLM-L6-v2` + pgvector HNSW (T2.10–T2.11)

- **What it is:** turn each problem's statement (or name + tags + rating when
  there's no statement) into a 384-dimensional vector. Problems with similar
  vectors (cosine similarity) are about similar things. HNSW is an approximate
  nearest-neighbour index inside Postgres.
- **Why:** this powers "similar problems" in Phase 3. It isn't a feature of the
  solve model (yet). MiniLM is small and fast on a CPU, and 384 dimensions
  matches the `vector(384)` column.

### How the models are judged

| metric | answers | why |
|---|---|---|
| **log loss** | are the probabilities right? | the main number; punishes confident mistakes |
| **ROC AUC** | does it rank solvable above unsolvable? | ignores the 95/5 imbalance |
| **ECE + reliability plot** | does "70%" mean 70%? | `p_solve` is shown to users |
| accuracy | — | useless here: always guessing "solved" scores 95.1% |

Report the metrics **per rating band** too. The sample is stratified, so one
pooled number hides whether the model works for <1000 users and for 2600+ users
alike.

---

## 5. Trade-offs worth thinking about

**Time split vs. random split.** A random split puts a user's 2026 attempts in
training and their 2025 attempts in test, so the model "knows" the future, and
the numbers look much better than they will in production. A time split matches
the real job (predict tomorrow from today), at the cost of a smaller, more
recent test set. A third option, holding out whole *users*, measures cold start
for new users. That's a different question; you could add it later as a second
evaluation.

**The label: "eventually solved" (95%) vs. "solved on the first try" (58%).**
The guide uses "eventually solved". It is the natural meaning of "can I solve
this?", but it is very imbalanced, and it can't tell "solved alone" from "solved
after reading the editorial". "Solved on the first try" or "solved within k
submissions" is better balanced and closer to contest conditions, but it
punishes careless WAs. Stick with the guide's label for now. In T2.1, look at
how many attempts would even land in the 0.4–0.7 band; if almost none do, the
label is worth revisiting.

**Selection bias.** Users choose what they attempt, so the model learns
P(solve | the user chose to try it). In Phase 3 it scores problems the user has
*not* chosen. Those tend to be harder or off their usual topics, so predictions
there may be optimistic. Nothing in the data fixes this. Be aware of it, and
check the predictions on rating gaps the user rarely tries.

**The stratified sample.** It is good for the model (strong users are well
represented), but it is not Codeforces as a whole. For model *quality*, per-band
metrics answer the right question. For *population* statistics, re-weight by
band (`docs/data.md` has the real band sizes).

**Heavy users dominate the loss.** The 99th-percentile user has about 14× as
many rows as the median user, so the model mostly learns "the heavy users'
behaviour". Weighting each row by 1 / (that user's row count) treats users
equally, but makes the training signal noisier. Start unweighted. If per-band
metrics show the model failing on light users, try the weights.

**MLP vs. gradient-boosted trees.** On tabular data like this, gradient-boosted
trees (LightGBM, XGBoost) are often as good as or better than an MLP, with less
tuning, and they can also be exported to ONNX. The guide picks the MLP because
the goal is to learn PyTorch and because `EmbeddingBag` handles the
variable-length tags nicely. If the MLP struggles to beat logistic regression,
LightGBM is a good extra baseline and a fair point to raise in `docs/eval.md`.

**Hand-built history features vs. a sequence model (GRU).** Hand-built features
are cheap, explainable ("weak tag: dp, 38%") and easy to serve: the server
computes a few numbers. A GRU might learn more but needs the user's whole recent
history at serving time, and explanations get harder. That's why it is a
stretch goal.

**Problem rating leaks a little.** Codeforces sets a problem's rating *after* its
contest, from how participants did, so an attempt made during the contest uses a
number that didn't exist yet. It is a property of the problem, not of this
user's future, and the model needs it, so keep it. Just know that the very first
attempts on a new problem are slightly easier to predict here than in real life.

**Cold start.** 3.9% of attempts come before the user's first rated contest, so
there is no rating yet. Codeforces starts new accounts at 1400 internally (the
profile shows 0). Fill a default and add a "has no rating yet" flag column, so
the model can treat those rows differently.

**Lost gym submissions.** They don't change the labels (gym problems have no
rating or tags, so they were never training examples), but "how many problems
has this user tried" is understated for strong users. Prefer features computed
only over problemset problems, which are complete on both sides.

**Serving through ONNX vs. PyTorch.** ONNX Runtime is a small, fast, CPU-only
dependency, and it fixes the model as a file with a known input shape. The cost:
the server must build *identical* inputs (same tag vocabulary, same
normalization), so these go into `artifacts/meta.json`, and the parity test
(T2.9) proves the two match.

**HNSW vs. an exact scan.** With 11,637 problems, an exact cosine scan takes a
few milliseconds, so HNSW isn't needed for speed yet. It's in the plan to learn
how vector indexes work in Postgres, and so the design still works if the table
grows. The cost is approximate results and a build-time parameter to tune
(`ef_search`).

---

## 6. What to read

### Concepts (start here)

- Google, [Machine Learning Crash Course](https://developers.google.com/machine-learning/crash-course):
  the logistic regression, classification (ROC/AUC) and "Datasets,
  generalization and overfitting" modules.
- scikit-learn, [Common pitfalls: data leakage](https://scikit-learn.org/stable/common_pitfalls.html#data-leakage):
  why T2.2 and T2.3 are strict.
- Google, [Rules of Machine Learning](https://developers.google.com/machine-learning/guides/rules-of-ml):
  "start with a simple model and good metrics", the philosophy behind the baselines.
- Andrej Karpathy, [A Recipe for Training Neural Networks](https://karpathy.github.io/2019/04/25/recipe/):
  practical habits for T2.5 (overfit one batch first, check your loss at init).
- [Elo rating system](https://en.wikipedia.org/wiki/Elo_rating_system) and
  [Item response theory](https://en.wikipedia.org/wiki/Item_response_theory)
  (read the Rasch / 1PL part): what Baseline A really is.
- Mike Mirzayanov, [Open Codeforces Rating System](https://codeforces.com/blog/entry/20762):
  how user ratings are computed.
- Guo et al. 2017, [On Calibration of Modern Neural Networks](https://arxiv.org/abs/1706.04599):
  the paper behind temperature scaling (sections 1–4 are enough).
- Piech et al. 2015, [Deep Knowledge Tracing](https://arxiv.org/abs/1506.05908):
  the idea behind T2.8.
- Malkov & Yashunin 2016, [HNSW](https://arxiv.org/abs/1603.09320): how the
  vector index works (the figures are enough).
- [Dive into Deep Learning](https://d2l.ai/): a free textbook with PyTorch code
  if you want the theory behind MLPs, embeddings and GRUs from zero.

### Data loading and exploration (T2.1)

- psycopg 3: [basic usage](https://www.psycopg.org/psycopg3/docs/basic/usage.html),
  [how Postgres types become Python types](https://www.psycopg.org/psycopg3/docs/basic/adapt.html)
- pandas: [10 minutes to pandas](https://pandas.pydata.org/docs/user_guide/10min.html),
  [`merge_asof`](https://pandas.pydata.org/docs/reference/api/pandas.merge_asof.html),
  [`explode`](https://pandas.pydata.org/docs/reference/api/pandas.DataFrame.explode.html),
  [groupby](https://pandas.pydata.org/docs/user_guide/groupby.html),
  [windowing / expanding](https://pandas.pydata.org/docs/user_guide/window.html),
  [categorical dtype](https://pandas.pydata.org/docs/user_guide/categorical.html)
- matplotlib: [quick start](https://matplotlib.org/stable/users/explain/quick_start.html)

### Baselines and evaluation (T2.4, T2.6, T2.7)

- scikit-learn: [logistic regression](https://scikit-learn.org/stable/modules/linear_model.html#logistic-regression),
  [preprocessing / StandardScaler](https://scikit-learn.org/stable/modules/preprocessing.html),
  [metrics (log loss, ROC AUC)](https://scikit-learn.org/stable/modules/model_evaluation.html),
  [probability calibration](https://scikit-learn.org/stable/modules/calibration.html)
- Optional extra baseline: [LightGBM docs](https://lightgbm.readthedocs.io/)

### PyTorch (T2.5, T2.8)

- [Learn the Basics](https://pytorch.org/tutorials/beginner/basics/intro.html)
  (tensors, datasets, model, training loop: all of it)
- [`torch.utils.data`](https://pytorch.org/docs/stable/data.html) (`Dataset`, `DataLoader`)
- [`nn.EmbeddingBag`](https://pytorch.org/docs/stable/generated/torch.nn.EmbeddingBag.html),
  [`BCEWithLogitsLoss`](https://pytorch.org/docs/stable/generated/torch.nn.BCEWithLogitsLoss.html),
  [`AdamW`](https://pytorch.org/docs/stable/generated/torch.optim.AdamW.html),
  [`nn.GRU`](https://pytorch.org/docs/stable/generated/torch.nn.GRU.html)
- [Reproducibility](https://pytorch.org/docs/stable/notes/randomness.html) (fixing seeds)

### Export and serving (T2.9)

- [PyTorch ONNX export](https://pytorch.org/docs/stable/onnx.html)
- [ONNX Runtime, Python quick start](https://onnxruntime.ai/docs/get-started/with-python.html)

### Statements and embeddings (T2.10, T2.11)

- [`open-r1/codeforces` dataset card](https://huggingface.co/datasets/open-r1/codeforces)
  (check the license) and Hugging Face [`datasets` quick start](https://huggingface.co/docs/datasets/quickstart)
- [sentence-transformers docs](https://sbert.net/) and the
  [`all-MiniLM-L6-v2` model card](https://huggingface.co/sentence-transformers/all-MiniLM-L6-v2)
- [pgvector README](https://github.com/pgvector/pgvector): HNSW indexes,
  `vector_cosine_ops`, the `<=>` operator
