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

- Elo ranks the attempts well, but its probabilities are much too low (mean
  0.59, while the real rate is 0.955), so its log loss is worse than the
  constant's.
- Baseline B fills missing values with the train median and adds "was missing"
  columns, takes `log1p` of `n_contests`, `days_since_solve` and `tag_n`, and
  scales with `StandardScaler`. Everything is fitted on train only.
- Code: `ml/src/cfcoach_ml/baselines.py`. Run
  `python -m cfcoach_ml.baselines` from `ml/` to write
  `ml/artifacts/metrics.json`.
