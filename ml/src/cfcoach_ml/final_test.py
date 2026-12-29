import json

import numpy as np
import pandas as pd
import torch

from cfcoach_ml import db
from cfcoach_ml.baselines import ARTIFACTS, elo_proba, make_logreg, make_prep, score
from cfcoach_ml.calibrate import calibration_table, ece, sigmoid, val_logits
from cfcoach_ml.features import FEATURES, build_features
from cfcoach_ml.labels import add_label
from cfcoach_ml.mlp import AttemptDataset, SolveModel, encode_tags
from cfcoach_ml.split import time_split

RESULT = ARTIFACTS / "test_metrics.json"


def mlp_logits(train: pd.DataFrame, df: pd.DataFrame) -> np.ndarray:
    """The T2.5 MLP's logits for every row of df (prep fitted on train, as before)."""
    prep = make_prep().fit(train[FEATURES])
    saved = torch.load(ARTIFACTS / "mlp.pt")
    vocab = saved["vocab"]
    ds = AttemptDataset(
        prep.transform(df[FEATURES]), encode_tags(df["tags"], vocab), df["y"].to_numpy()
    )
    model = SolveModel(ds.x.shape[1], len(vocab) + 1)
    model.load_state_dict(saved["state_dict"])
    return val_logits(model, ds)


def evaluate(y: np.ndarray, p: np.ndarray) -> dict[str, float]:
    """AUC, log loss and the 10-bin ECE of the probabilities p."""
    return {**score(y, p), "ece": round(ece(calibration_table(p, y)), 4)}


def to_markdown(models: dict[str, dict]) -> str:
    """The results as rows of a Markdown table."""
    lines = ["| model | AUC | log loss | ECE |", "|---|---|---|---|"]
    for name, m in models.items():
        lines.append(
            f"| {name} | {m['auc']:.4f} | {m['log_loss']:.4f} | {m['ece']:.4f} |"
        )
    return "\n".join(lines)


def main(split: str = "test") -> None:
    if split == "test" and RESULT.exists():
        raise SystemExit(f"{RESULT} exists: the test split was already used once")
    tables = db.load_attempts(), db.load_problems(), db.load_rating_history()
    train, val, test = time_split(add_label(build_features(*tables)))
    df = {"val": val, "test": test}[split]
    y = df["y"].to_numpy()
    rated = df["problem_rating"].notna().to_numpy()  # new problems have no rating yet

    base = float(train["y"].mean())
    logreg = make_logreg().fit(train[FEATURES], train["y"])
    z = mlp_logits(train, df)
    t = json.loads((ARTIFACTS / "calibration.json").read_text())["temperature"]
    probas = {
        "elo": elo_proba(df, base),
        "logreg": logreg.predict_proba(df[FEATURES])[:, 1],
        "mlp (no T)": sigmoid(z),
        "mlp": sigmoid(z / t),
    }
    result = {
        "split": split,
        "rows": len(df),
        "solve_rate": round(float(y.mean()), 4),
        "temperature": t,
        "models": {name: evaluate(y, p) for name, p in probas.items()},
        "rated_rows": int(rated.sum()),
        "rated_only": {
            name: evaluate(y[rated], p[rated]) for name, p in probas.items()
        },
    }
    print(json.dumps(result, indent=2))
    print(to_markdown(result["models"]))
    print(to_markdown(result["rated_only"]))
    if split == "test":
        RESULT.write_text(json.dumps(result, indent=2) + "\n")


if __name__ == "__main__":
    main()
