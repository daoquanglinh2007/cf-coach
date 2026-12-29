import copy
import json
import random

import numpy as np
import pandas as pd
import torch
from torch import nn
from torch.utils.data import DataLoader, Dataset

from cfcoach_ml import db
from cfcoach_ml.baselines import ARTIFACTS, make_prep, score
from cfcoach_ml.features import FEATURES, build_features
from cfcoach_ml.labels import add_label
from cfcoach_ml.split import time_split

SEED = 0


def set_seed(seed: int = SEED) -> None:
    """Make every random choice repeatable."""
    random.seed(seed)
    np.random.seed(seed)
    torch.manual_seed(seed)


def make_vocab(tags: pd.Series) -> dict[str, int]:
    """Tag name -> index, starting at 1. Index 0 is padding (and unknown tags)."""
    names = sorted(set(tags.explode().dropna()))
    return {name: i + 1 for i, name in enumerate(names)}


def encode_tags(tags: pd.Series, vocab: dict[str, int]) -> np.ndarray:
    """One row per attempt with its tag indices, padded with 0 to one width."""
    rows = [[vocab.get(t, 0) for t in ts] for ts in tags]
    width = max([1] + [len(r) for r in rows])
    out = np.zeros((len(rows), width), dtype=np.int64)
    for i, r in enumerate(rows):
        out[i, : len(r)] = r
    return out


class AttemptDataset(Dataset):
    """Numeric features, tag indices and the label of each attempt, as tensors."""

    def __init__(self, x: np.ndarray, tags: np.ndarray, y: np.ndarray) -> None:
        self.x = torch.tensor(x, dtype=torch.float32)
        self.tags = torch.tensor(tags, dtype=torch.int64)
        self.y = torch.tensor(y, dtype=torch.float32)

    def __len__(self) -> int:
        return len(self.y)

    def __getitem__(self, i: int):
        return self.x[i], self.tags[i], self.y[i]


class SolveModel(nn.Module):
    """Mean tag embedding + numeric features -> 2 hidden layers -> one logit."""

    def __init__(self, n_num: int, n_tags: int, tag_dim: int = 16, hidden: int = 64):
        super().__init__()
        self.tags = nn.EmbeddingBag(n_tags, tag_dim, mode="mean", padding_idx=0)
        self.mlp = nn.Sequential(
            nn.Linear(n_num + tag_dim, hidden),
            nn.ReLU(),
            nn.Dropout(0.1),
            nn.Linear(hidden, hidden),
            nn.ReLU(),
            nn.Linear(hidden, 1),
        )

    def forward(self, x: torch.Tensor, tags: torch.Tensor) -> torch.Tensor:
        h = torch.cat([x, self.tags(tags)], dim=1)
        return self.mlp(h).squeeze(1)


def predict(model: SolveModel, loader: DataLoader) -> np.ndarray:
    """Probabilities for every row of the loader, in order."""
    model.eval()
    with torch.no_grad():
        out = [torch.sigmoid(model(x, tags)) for x, tags, _ in loader]
    return torch.cat(out).numpy()


def train_mlp(
    train_ds: AttemptDataset,
    val_ds: AttemptDataset,
    n_tags: int,
    max_epochs: int = 20,
    patience: int = 3,
) -> SolveModel:
    """Train with AdamW; keep the epoch with the best val AUC."""
    set_seed()
    model = SolveModel(train_ds.x.shape[1], n_tags)
    opt = torch.optim.AdamW(model.parameters(), lr=1e-3, weight_decay=1e-4)
    loss_fn = nn.BCEWithLogitsLoss()
    train_dl = DataLoader(
        train_ds,
        batch_size=1024,
        shuffle=True,
        generator=torch.Generator().manual_seed(SEED),
    )
    val_dl = DataLoader(val_ds, batch_size=8192)

    best_auc, best_state, bad_epochs = 0.0, None, 0
    for epoch in range(1, max_epochs + 1):
        model.train()
        total = 0.0
        for x, tags, y in train_dl:
            opt.zero_grad()
            loss = loss_fn(model(x, tags), y)
            loss.backward()
            opt.step()
            total += loss.item() * len(y)
        m = score(val_ds.y.numpy(), predict(model, val_dl))
        print(
            f"epoch {epoch:2d}  train loss {total / len(train_ds):.4f}  "
            f"val auc {m['auc']:.4f}  val log loss {m['log_loss']:.4f}"
        )
        if m["auc"] > best_auc:
            best_auc = m["auc"]
            best_state = copy.deepcopy(model.state_dict())
            bad_epochs = 0
        else:
            bad_epochs += 1
            if bad_epochs == patience:
                print(f"no better val auc for {patience} epochs: stop")
                break
    model.load_state_dict(best_state)
    return model


def main() -> None:
    tables = db.load_attempts(), db.load_problems(), db.load_rating_history()
    train, val, _ = time_split(add_label(build_features(*tables)))
    prep = make_prep().fit(train[FEATURES])
    vocab = make_vocab(train["tags"])

    def dataset(df: pd.DataFrame) -> AttemptDataset:
        x = prep.transform(df[FEATURES])
        return AttemptDataset(x, encode_tags(df["tags"], vocab), df["y"].to_numpy())

    train_ds, val_ds = dataset(train), dataset(val)
    model = train_mlp(train_ds, val_ds, n_tags=len(vocab) + 1)
    m = score(val["y"], predict(model, DataLoader(val_ds, batch_size=8192)))

    path = ARTIFACTS / "metrics.json"
    metrics = json.loads(path.read_text())
    metrics["models"]["mlp"] = m
    path.write_text(json.dumps(metrics, indent=2) + "\n")
    torch.save({"state_dict": model.state_dict(), "vocab": vocab}, ARTIFACTS / "mlp.pt")
    print(json.dumps(metrics["models"], indent=2))


if __name__ == "__main__":
    main()