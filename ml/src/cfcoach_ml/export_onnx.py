import json

import numpy as np
import onnxruntime as ort
import pandas as pd
import torch
from sklearn.compose import ColumnTransformer
from torch import nn

from cfcoach_ml import db
from cfcoach_ml.baselines import ARTIFACTS, make_prep
from cfcoach_ml.features import FEATURES, build_features
from cfcoach_ml.labels import add_label
from cfcoach_ml.mlp import SolveModel, encode_tags
from cfcoach_ml.split import time_split

MODEL = ARTIFACTS / "model.onnx"
META = ARTIFACTS / "meta.json"


def prep_columns(prep: ColumnTransformer) -> list[dict]:
    """One dict per column of the fitted prep's output, in order, with the numbers
    needed to build that column without scikit-learn."""
    columns = []
    for name, pipe, feats in prep.transformers_:
        if name == "remainder":
            continue
        imputer = pipe.named_steps["simpleimputer"]
        scaler = pipe.named_steps["standardscaler"]
        outs = [
            (f, "value", float(imputer.statistics_[i])) for i, f in enumerate(feats)
        ]
        outs += [(feats[i], "missing", None) for i in imputer.indicator_.features_]
        for j, (feature, kind, fill) in enumerate(outs):
            columns.append(
                {
                    "feature": feature,
                    "kind": kind,
                    "log": name == "log",
                    "fill": fill,
                    "mean": float(scaler.mean_[j]),
                    "scale": float(scaler.scale_[j]),
                }
            )
    return columns


def build_inputs(columns: list[dict], df: pd.DataFrame) -> np.ndarray:
    """The same numbers as prep.transform(df[FEATURES]), from the dicts only."""
    x = np.empty((len(df), len(columns)))
    for j, c in enumerate(columns):
        v = df[c["feature"]].to_numpy(dtype="float64")
        if c["log"]:
            v = np.log1p(v)
        if c["kind"] == "missing":
            v = np.isnan(v).astype("float64")
        else:
            v = np.where(np.isnan(v), c["fill"], v)
        x[:, j] = (v - c["mean"]) / c["scale"]
    return x.astype(np.float32)


class Served(nn.Module):
    """The MLP with the temperature and the sigmoid inside: (x, tags) -> p_solve."""

    def __init__(self, model: SolveModel, temperature: float) -> None:
        super().__init__()
        self.model = model
        self.temperature = temperature

    def forward(self, x: torch.Tensor, tags: torch.Tensor) -> torch.Tensor:
        # EmbeddingBag would export as a Loop over the rows (slow), so take
        # the mean of the non-padding tag vectors by hand.
        emb = nn.functional.embedding(tags, self.model.tags.weight)
        mask = (tags != 0).unsqueeze(2).to(emb.dtype)
        mean = (emb * mask).sum(1) / mask.sum(1).clamp(min=1)
        logit = self.model.mlp(torch.cat([x, mean], dim=1)).squeeze(1)
        return torch.sigmoid(logit / self.temperature)


def load_served(n_num: int) -> tuple[Served, dict[str, int]]:
    """The T2.5 model and the T2.6 temperature, ready for inference."""
    saved = torch.load(ARTIFACTS / "mlp.pt")
    model = SolveModel(n_num, len(saved["vocab"]) + 1)
    model.load_state_dict(saved["state_dict"])
    t = json.loads((ARTIFACTS / "calibration.json").read_text())["temperature"]
    return Served(model, t).eval(), saved["vocab"]


def export(served: Served, x: torch.Tensor, tags: torch.Tensor) -> None:
    """Write model.onnx; the batch size and the number of tags can change."""
    batch, n_tags = torch.export.Dim("batch"), torch.export.Dim("n_tags")
    torch.onnx.export(
        served,
        (x, tags),
        MODEL,
        input_names=["x", "tags"],
        output_names=["p_solve"],
        dynamic_shapes={"x": {0: batch}, "tags": {0: batch, 1: n_tags}},
        external_data=False,  # one file, weights inside
        verbose=False,
    )


def onnx_proba(x: np.ndarray, tags: np.ndarray) -> np.ndarray:
    """p_solve from model.onnx with ONNX Runtime."""
    session = ort.InferenceSession(MODEL, providers=["CPUExecutionProvider"])
    return session.run(None, {"x": x, "tags": tags})[0]


def main() -> None:
    tables = db.load_attempts(), db.load_problems(), db.load_rating_history()
    train, val, _ = time_split(add_label(build_features(*tables)))
    prep = make_prep().fit(train[FEATURES])
    columns = prep_columns(prep)
    x = build_inputs(columns, val)
    diff = np.abs(x - prep.transform(val[FEATURES]).astype(np.float32)).max()
    print(f"{len(columns)} input columns, max diff vs scikit-learn: {diff:.2e}")

    served, vocab = load_served(x.shape[1])
    tags = encode_tags(val["tags"], vocab)
    export(served, torch.tensor(x[:4]), torch.tensor(tags[:4]))
    meta = {
        "features": FEATURES,
        "columns": columns,
        "vocab": vocab,
        "temperature": served.temperature,
    }
    META.write_text(json.dumps(meta, indent=2) + "\n")

    rows = np.random.default_rng(0).choice(len(val), size=1000, replace=False)
    xs, ts = x[rows], tags[rows]
    with torch.no_grad():
        p_torch = served(torch.tensor(xs), torch.tensor(ts)).numpy()
    diff = np.abs(p_torch - onnx_proba(xs, ts)).max()
    print(f"1000 val rows, max |PyTorch - ONNX Runtime|: {diff:.2e}")


if __name__ == "__main__":
    main()
