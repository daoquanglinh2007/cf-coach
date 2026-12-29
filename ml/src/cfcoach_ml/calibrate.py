import json
from pathlib import Path

import numpy as np
import pandas as pd
import torch
from matplotlib.figure import Figure
from scipy.optimize import minimize_scalar
from sklearn.metrics import log_loss
from torch.utils.data import DataLoader

from cfcoach_ml import db
from cfcoach_ml.baselines import ARTIFACTS, make_prep, score
from cfcoach_ml.features import FEATURES, build_features
from cfcoach_ml.labels import add_label
from cfcoach_ml.mlp import AttemptDataset, SolveModel, encode_tags
from cfcoach_ml.split import time_split

N_BINS = 10
DOCS = Path(__file__).resolve().parents[3] / "docs"


def sigmoid(z: np.ndarray) -> np.ndarray:
    """Logits -> probabilities."""
    return 1 / (1 + np.exp(-z))


def val_logits(model: SolveModel, ds: AttemptDataset) -> np.ndarray:
    """The model's logits for every row of ds, in order, as float64."""
    model.eval()
    with torch.no_grad():
        z = [model(x, tags) for x, tags, _ in DataLoader(ds, batch_size=8192)]
    return torch.cat(z).numpy().astype("float64")


def calibration_table(
    p: np.ndarray, y: np.ndarray, n_bins: int = N_BINS
) -> pd.DataFrame:
    """Equal-count bins by p: rows, mean predicted p and real solve rate per bin."""
    df = pd.DataFrame(
        {"bin": pd.qcut(p, n_bins, labels=False, duplicates="drop"), "p": p, "y": y}
    )
    return df.groupby("bin").agg(n=("y", "size"), p=("p", "mean"), y=("y", "mean"))


def ece(table: pd.DataFrame) -> float:
    """Expected calibration error: the mean |p - y| over the bins, weighted by rows."""
    w = table["n"] / table["n"].sum()
    return float((w * (table["p"] - table["y"]).abs()).sum())


def fit_temperature(z: np.ndarray, y: np.ndarray) -> float:
    """The T > 0 that gives sigmoid(z / T) the smallest log loss."""
    res = minimize_scalar(
        lambda t: log_loss(y, sigmoid(z / t)), bounds=(0.05, 20), method="bounded"
    )
    return float(res.x)


def plot(
    before: pd.DataFrame, after: pd.DataFrame, temperature: float, path: Path
) -> None:
    """Predicted vs real solve rate per bin, before and after temperature scaling."""
    fig = Figure(figsize=(5, 5))
    ax = fig.subplots()
    lo = min(before["p"].min(), before["y"].min()) - 0.02
    ax.plot([lo, 1], [lo, 1], color="gray", linestyle="--", label="perfect")
    ax.plot(before["p"], before["y"], "o-", label=f"MLP (ECE {ece(before):.4f})")
    ax.plot(
        after["p"],
        after["y"],
        "s-",
        label=f"T = {temperature:.3f} (ECE {ece(after):.4f})",
    )
    ax.set(
        xlim=(lo, 1),
        ylim=(lo, 1),
        xlabel="mean predicted p_solve",
        ylabel="real solve rate",
        title=f"Val calibration, {len(before)} equal-count bins",
    )
    ax.legend()
    fig.tight_layout()
    fig.savefig(path, dpi=120)


def main() -> None:
    tables = db.load_attempts(), db.load_problems(), db.load_rating_history()
    train, val, _ = time_split(add_label(build_features(*tables)))
    prep = make_prep().fit(train[FEATURES])  # the same fit as in mlp.py
    saved = torch.load(ARTIFACTS / "mlp.pt")
    vocab = saved["vocab"]
    y = val["y"].to_numpy()
    ds = AttemptDataset(
        prep.transform(val[FEATURES]), encode_tags(val["tags"], vocab), y
    )
    model = SolveModel(ds.x.shape[1], len(vocab) + 1)
    model.load_state_dict(saved["state_dict"])

    z = val_logits(model, ds)
    t = fit_temperature(z, y)
    before = calibration_table(sigmoid(z), y)
    after = calibration_table(sigmoid(z / t), y)
    result = {
        "temperature": round(t, 4),
        "n_bins": N_BINS,
        "before": {**score(y, sigmoid(z)), "ece": round(ece(before), 4)},
        "after": {**score(y, sigmoid(z / t)), "ece": round(ece(after), 4)},
    }
    print(before.round(4).to_string())
    print(after.round(4).to_string())
    print(json.dumps(result, indent=2))

    (ARTIFACTS / "calibration.json").write_text(json.dumps(result, indent=2) + "\n")
    plot(before, after, t, DOCS / "calibration.png")


if __name__ == "__main__":
    main()
