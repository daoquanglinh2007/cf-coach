# CF Coach — Evaluation

All numbers are on the **val** part of the T2.2 split (2026-06-22 to
2026-09-30, 98,466 attempts), with the label "solved within 7 days" (val rate
0.955). The test part is not used until T2.7.

## Baselines (T2.4)

| model | inputs | val AUC | val log loss |
|---|---|---|---|
| constant | the train solve rate (0.933) for every row | 0.5000 | 0.1886 |
| Elo (Baseline A) | user rating and problem rating | 0.6782 | 0.9523 |
| logistic regression (Baseline B) | the 9 features from T2.3 | 0.7314 | 0.1714 |
| logistic regression | the 21 features (T2.5, see below) | 0.7565 | 0.1645 |

- Elo ranks the attempts well, but its probabilities are much too low (mean
  0.59, while the real rate is 0.955), so its log loss is worse than the
  constant's.
- Baseline B fills missing values with the train median and adds "was missing"
  columns, takes `log1p` of the long-tailed counts (`LOG_COLS`), and scales
  with `StandardScaler`. Everything is fitted on train only.
- The code now uses the 21 features, so `python -m cfcoach_ml.baselines` gives
  the second logistic regression row. The 0.7314 row is the T2.4 result.
- Code: `ml/src/cfcoach_ml/baselines.py`. Run
  `python -m cfcoach_ml.baselines` from `ml/` to write
  `ml/artifacts/metrics.json`.

## MLP (T2.5)

| model | inputs | val AUC | val log loss |
|---|---|---|---|
| MLP | the 9 features and the tag names | 0.7626 | 0.1670 |
| **MLP (used from now on)** | **the 21 features and the tag names** | **0.7983** | **0.1554** |

- Both beat Baseline B (0.7314). With the 21 features the MLP is 0.042 AUC
  better than logistic regression on the same features.
- The 12 new features (all leak-free, checked by the cut-at-t test):
  - `user_known_n`, `user_rate`: the user's earlier attempts whose 7-day label
    is already known at t (an attempt at t' is known at t' + 7 days), and their
    smoothed solve rate (s + 1) / (n + 2).
  - `band_n`, `band_rate`: the same, only for problems in the same 200-rating
    band as this one.
  - `att_7d`, `att_30d`, `solves_30d`: attempts in the last 7 and 30 days, and
    solves in the last 30 days, all strictly before t.
  - `last_delta`: the rating change of the last contest before t (missing for
    the first contest). `peak_gap`: the best rating before t minus the current
    rating.
  - `letter`: the problem letter (A = 0, B = 1, ...; missing for contest 921,
    which uses 01, 02, ...). `n_tags`: the number of tags without `*special`.
  - `problem_age`: days since anyone in the data first tried this problem.
- Model: tag embedding (`EmbeddingBag`, 16 dims, mean) joined with the prepared
  numeric features (the Baseline B preparation), then Linear 64 → ReLU →
  Dropout 0.1 → Linear 64 → ReLU → Linear 1. 7,729 parameters.
- Training: `BCEWithLogitsLoss`, AdamW (lr 1e-3, weight decay 1e-4), batch 1024,
  early stopping on val AUC with patience 3, seed 0. The best epoch was 11 of 14
  (about 0.003 AUC of epoch-to-epoch noise).
- Code: `ml/src/cfcoach_ml/mlp.py`. Run `python -m cfcoach_ml.mlp` from `ml/`
  after the baselines; it adds `mlp` to `metrics.json` and saves
  `ml/artifacts/mlp.pt`.

## Other models tried (not used)

| model | inputs | val AUC | val log loss |
|---|---|---|---|
| gradient boosting (`HistGradientBoostingClassifier`, 31 leaves) | the 21 features and one 0/1 column per tag | 0.8062 | 0.1540 |
| MLP + user and problem ID embeddings (16 dims each) | the 9 features and the tag names | 0.7631 | 0.1855 |
| MLP + user and problem ID embeddings | the 21 features and the tag names | 0.7779 | 0.1644 |

- Gradient boosting scores about 0.008 AUC higher than the MLP and trains in
  2 minutes. We keep the MLP because the rest of the project (ONNX export,
  serving) is built around PyTorch.
- The ID embeddings overfit: the train loss keeps going down, but the val log
  loss gets worse after epoch 1 (the model has about 214,000 parameters instead
  of about 7,000). Also, 47% of val rows have a problem that is not in train.
- These were scratch experiments; their code is not in the repo.

## Calibration (T2.6)

![val calibration](calibration.png)

| | val AUC | val log loss | ECE (10 bins) |
|---|---|---|---|
| MLP | 0.7983 | 0.1554 | 0.0024 |
| MLP with temperature T = 0.9853 | 0.7983 | 0.1554 | 0.0019 |

- 10 equal-count bins of val rows by predicted p (about 9,850 rows each).
  Equal-width bins would put 88% of the rows in the 0.9–1.0 bin, because
  95.5% of val attempts are solved.
- ECE = the mean |mean p − real rate| over the bins, weighted by rows. We call
  it poor above 0.01 (the coach shows whole percentages). The MLP is already
  well calibrated: 0.0024.
- The biggest gap is the hardest 10% of attempts: predicted 0.799, real 0.812.
- The ECE is mostly made of the rows above 0.9. Below that there are few rows
  and bigger gaps: predicted 0.5–0.6 → mean 0.556, real 0.491 (340 rows);
  0.7–0.8 → mean 0.758, real 0.796 (1,884 rows). One temperature can't fix
  this. Look again (for example with isotonic regression) when there is more
  data.
- Temperature scaling (`sigmoid(logit / T)`, T fitted on val by log loss) gives
  T = 0.985, almost 1. It doesn't change the AUC. Fitting T on the first half
  of val (by time) and measuring on the second half also lowered the ECE (0.0024
  → 0.0017), so we keep it: the served model uses `sigmoid(logit / 0.9853)`.
- Code: `ml/src/cfcoach_ml/calibrate.py`. Run `python -m cfcoach_ml.calibrate`
  from `ml/` after `mlp.py`. It writes `ml/artifacts/calibration.json` and this
  plot.

## Final test (T2.7)

Run once, on 2026-12-29, with `python -m cfcoach_ml.final_test` from `ml/`. The
test part is 2026-10-07 to 2026-12-18 (94,989 attempts, solve rate 0.9552). All
models were fitted on train and chosen on val before this run, and nothing was
changed after it. Before the run, the same script was run on val, and it gave
exactly the val numbers above.

All test rows:

| model | AUC | log loss | ECE |
|---|---|---|---|
| elo | 0.6051 | 0.8109 | 0.2891 |
| logreg | 0.7062 | 0.1752 | 0.0230 |
| mlp (no T) | 0.7433 | 0.1843 | 0.0316 |
| mlp | 0.7433 | 0.1841 | 0.0307 |

Only rows whose problem has a rating (72,667 rows):

| model | AUC | log loss | ECE |
|---|---|---|---|
| elo | 0.6426 | 1.0005 | 0.3716 |
| logreg | 0.7335 | 0.1642 | 0.0103 |
| mlp (no T) | 0.7829 | 0.1546 | 0.0017 |
| mlp | 0.7829 | 0.1547 | 0.0019 |

- The model order holds on test in both tables: by AUC, MLP > logistic
  regression > Elo.
- 23.5% of test rows are problems without a Codeforces rating yet (new
  contests, rated some weeks later), against 0.09% in val. For them the models
  don't know the problem's difficulty.
- **Rated problems:** the MLP is close to val (AUC 0.7829 vs 0.7982, log loss
  0.1546 vs 0.1552) and still well calibrated (ECE 0.0017).
- **All rows:** the MLP's AUC drops to 0.7433, and it is poorly calibrated
  (ECE 0.0307, above our 0.01 line). Its log loss (0.1841) is even worse than
  the logistic regression's (0.1752). Train had almost no unrated problems, so
  the MLP never learned what to do when the rating is missing.
- So `p_solve` can be trusted for rated problems, not for unrated ones. The
  coach should not show a percentage for an unrated problem (or should use a
  fallback) — to handle in Phase 3, not by changing this model after the test.
- The temperature from T2.6 didn't help on rated test rows (ECE 0.0017 →
  0.0019, log loss 0.1546 → 0.1547). The change is tiny either way. It is kept,
  because it was chosen before the test.
- ECE uses 10 equal-count bins. Equal p values stay in one bin, so Elo (25.8%
  of test rows get its fallback value) has fewer bins.
- Known limit: `problem_rating` is the rating in the database today. For an
  attempt during or just after a contest, that rating was not public yet, so
  train and val may be a little too easy.
- Results: `ml/artifacts/test_metrics.json`. The script refuses to run on test
  again while that file exists.
