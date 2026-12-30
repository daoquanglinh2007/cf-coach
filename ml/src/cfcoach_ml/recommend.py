import json
from pathlib import Path

import numpy as np
import onnxruntime as ort
import pandas as pd

from cfcoach_ml.export_onnx import build_inputs
from cfcoach_ml.features import SPECIAL, T, build_features
from cfcoach_ml.mlp import encode_tags

WINDOW = (-200, 400)  # problem rating - user rating
BAND = (0.2, 0.6)  # quantiles of the user's own candidate p_solve
PER_TAG = 3
N_WEAK = 3
MIN_TRIES = 5


def current_rating(rating_history: pd.DataFrame, now: pd.Timestamp) -> float | None:
    """new_rating of the last contest strictly before now; None if there is none."""
    past = rating_history[rating_history["changed_at"] < now]
    if past.empty:
        return None
    return float(past.sort_values("changed_at", kind="stable")["new_rating"].iloc[-1])


def candidates(
    problems: pd.DataFrame,
    attempts: pd.DataFrame,
    rating: float,
    tags: list[str] | None = None,
) -> pd.DataFrame:
    """Rated problems in the window around `rating` that the user never tried,
    without *special; if `tags` is given, only problems with one of them."""
    lo, hi = rating + WINDOW[0], rating + WINDOW[1]
    keep = problems["rating"].between(lo, hi)
    keep &= ~problems["id"].isin(attempts["problem_id"])
    keep &= ~problems["tags"].map(lambda ts: SPECIAL in ts)
    if tags:
        keep &= problems["tags"].map(lambda ts: any(t in ts for t in tags))
    return problems[keep]


def weak_tags(
    attempts: pd.DataFrame,
    problems: pd.DataFrame,
    k: int = N_WEAK,
    min_tries: int = MIN_TRIES,
) -> dict[str, float]:
    """The k tags with the lowest solved / attempted (ties: by name), among tags
    with at least min_tries attempts and a rate below the user's overall rate in
    whole percents (as the reason shows it). Same rate as the profile endpoint."""
    a = attempts.join(problems.set_index("id")["tags"], on="problem_id")
    per_tag = a[["tags", "solved"]].explode("tags").rename(columns={"tags": "tag"})
    per_tag = per_tag[per_tag["tag"].notna() & (per_tag["tag"] != SPECIAL)]
    stats = per_tag.groupby("tag")["solved"].agg(["size", "mean"])
    below = (stats["mean"] * 100).round() < np.round(attempts["solved"].mean() * 100)
    stats = stats[(stats["size"] >= min_tries) & below]
    stats = stats.reset_index()
    stats = stats.sort_values(["mean", "tag"]).head(k)
    return dict(zip(stats["tag"], stats["mean"].astype(float)))


def features_now(
    attempts: pd.DataFrame,
    problems: pd.DataFrame,
    rating_history: pd.DataFrame,
    first_seen: pd.Series,
    cands: pd.DataFrame,
    handle: str,
    now: pd.Timestamp,
) -> pd.DataFrame:
    """The FEATURES of a first attempt at `now` on each candidate, built by the
    training code: one fake attempt row per candidate, added to the real ones."""
    past = attempts[attempts[T] < now]
    n, dtype = len(cands), past[T].dtype
    q = pd.DataFrame(
        {
            "handle": handle,
            "problem_id": cands["id"].to_numpy(),
            "solved": False,
            "n_submissions": 1,
            T: pd.Series(now, index=range(n), dtype=dtype),
            "solved_at": pd.Series(pd.NaT, index=range(n), dtype=dtype),
        }
    )
    both = pd.concat([past, q], ignore_index=True)
    f = build_features(both, problems, rating_history).iloc[len(past) :]
    # build_features only sees this user; training used everyone's first try
    seen = f["problem_id"].map(first_seen)
    f["problem_age"] = ((now - seen) / pd.Timedelta(days=1)).fillna(0.0)
    return f.reset_index(drop=True)


class Scorer:
    """model.onnx + meta.json, loaded once; call it on a features DataFrame."""

    def __init__(self, artifacts: Path) -> None:
        self.meta = json.loads((artifacts / "meta.json").read_text())
        self.session = ort.InferenceSession(
            artifacts / "model.onnx", providers=["CPUExecutionProvider"]
        )

    def __call__(self, features: pd.DataFrame) -> np.ndarray:
        x = build_inputs(self.meta["columns"], features)
        tags = encode_tags(features["tags"], self.meta["vocab"])
        return self.session.run(None, {"x": x, "tags": tags})[0]


def pick(
    scored: pd.DataFrame,
    weak: dict[str, float],
    rating: float,
    count: int,
    lo: float,
    hi: float,
    per_tag: int = PER_TAG,
) -> list[dict]:
    """Keep lo <= p <= hi; weak-tag problems first, then higher p first; at most
    per_tag problems for each tag. One dict per problem, with a reason."""
    s = scored[scored["p"].between(lo, hi)].copy()
    s["weak"] = s["tags"].map(lambda ts: [t for t in ts if t in weak])
    s["boost"] = s["weak"].map(bool)
    s = s.sort_values(["boost", "p", "id"], ascending=[False, False, True])
    used: dict[str, int] = {}
    out = []
    for row in s.itertuples():
        if any(used.get(t, 0) >= per_tag for t in row.tags):
            continue
        for t in row.tags:
            used[t] = used.get(t, 0) + 1
        if row.weak:
            t = min(row.weak, key=lambda t: (weak[t], t))
            reason = f"Weak tag: {t} ({weak[t]:.0%} solve rate)"
        else:
            reason = f"Rated {row.rating:.0f}, {row.rating - rating:+.0f} from your {rating:.0f}"
        out.append({"problem_id": row.id, "p_solve": float(row.p), "reason": reason})
        if len(out) == count:
            break
    return out


def recommend(
    handle: str,
    attempts: pd.DataFrame,
    problems: pd.DataFrame,
    rating_history: pd.DataFrame,
    first_seen: pd.Series,
    score,
    now: pd.Timestamp,
    count: int = 10,
    tags: list[str] | None = None,
) -> list[dict]:
    """Steps 1-5 of T3.1 for one user. `score` maps features to p_solve."""
    attempts = attempts[attempts[T] < now]
    rating = current_rating(rating_history, now)
    if rating is None:
        return []
    cands = candidates(problems, attempts, rating, tags)
    if cands.empty:
        return []
    f = features_now(attempts, problems, rating_history, first_seen, cands, handle, now)
    scored = cands.reset_index(drop=True).assign(p=score(f))
    lo, hi = np.quantile(scored["p"], BAND)
    return pick(scored, weak_tags(attempts, problems), rating, count, lo, hi)
