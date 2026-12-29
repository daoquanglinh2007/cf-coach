import json
from pathlib import Path

import numpy as np
import pandas as pd
from sklearn.compose import ColumnTransformer
from sklearn.impute import SimpleImputer
from sklearn.linear_model import LogisticRegression
from sklearn.metrics import log_loss, roc_auc_score
from sklearn.pipeline import Pipeline, make_pipeline
from sklearn.preprocessing import FunctionTransformer, StandardScaler

from cfcoach_ml import db
from cfcoach_ml.features import FEATURES, build_features
from cfcoach_ml.labels import add_label
from cfcoach_ml.split import time_split


def score(y, p) -> dict[str, float]:
    """AUC and log loss of the probabilities p for the 0/1 labels y."""
    return {
        "auc": round(float(roc_auc_score(y, p)), 4),
        "log_loss": round(float(log_loss(y, p)), 4),
    }


def elo_proba(df: pd.DataFrame, fallback: float) -> np.ndarray:
    """Elo probability from the two ratings; `fallback` where a rating is missing."""
    p = 1 / (1 + 10 ** ((df["problem_rating"] - df["user_rating"]) / 400))
    return p.fillna(fallback).to_numpy()


LOG_COLS = [
    "n_contests",
    "days_since_solve",
    "tag_n",
    "user_known_n",
    "band_n",
    "att_7d",
    "att_30d",
    "solves_30d",
    "problem_age",
]
PLAIN_COLS = [c for c in FEATURES if c not in LOG_COLS]


def make_prep() -> ColumnTransformer:
    """Fill missing values, take log1p of long-tailed columns, then scale."""
    log_part = make_pipeline(
        FunctionTransformer(np.log1p, feature_names_out="one-to-one"),
        SimpleImputer(strategy="median", add_indicator=True),
        StandardScaler(),
    )
    plain_part = make_pipeline(
        SimpleImputer(strategy="median", add_indicator=True), StandardScaler()
    )
    return ColumnTransformer(
        [("log", log_part, LOG_COLS), ("plain", plain_part, PLAIN_COLS)]
    )


def make_logreg() -> Pipeline:
    """make_prep(), then a logistic regression."""
    return make_pipeline(make_prep(), LogisticRegression(max_iter=1000))


def run_baselines(train: pd.DataFrame, val: pd.DataFrame) -> dict[str, dict]:
    """Fit on train only, score on val only."""
    base = float(train["y"].mean())
    logreg = make_logreg().fit(train[FEATURES], train["y"])
    return {
        "constant": score(val["y"], np.full(len(val), base)),
        "elo": score(val["y"], elo_proba(val, base)),
        "logreg": score(val["y"], logreg.predict_proba(val[FEATURES])[:, 1]),
    }


ARTIFACTS = Path(__file__).resolve().parents[2] / "artifacts"


def main() -> None:
    tables = db.load_attempts(), db.load_problems(), db.load_rating_history()
    train, val, _ = time_split(add_label(build_features(*tables)))
    metrics = {
        "split": "val",
        "n_train": len(train),
        "n_val": len(val),
        "models": run_baselines(train, val),
    }
    ARTIFACTS.mkdir(exist_ok=True)
    text = json.dumps(metrics, indent=2)
    (ARTIFACTS / "metrics.json").write_text(text + "\n")
    print(text)


if __name__ == "__main__":
    main()
