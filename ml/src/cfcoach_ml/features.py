import numpy as np
import pandas as pd

from cfcoach_ml.labels import HORIZON

T = "first_attempted_at"
SPECIAL = "*special"
FEATURES = [
    "user_rating",
    "n_contests",
    "problem_rating",
    "gap",
    "days_since_solve",
    "special",
    "tag_n",
    "tag_rate",
    "tag_rate_min",
    "user_known_n",
    "user_rate",
    "band_n",
    "band_rate",
    "att_7d",
    "att_30d",
    "solves_30d",
    "last_delta",
    "peak_gap",
    "letter",
    "n_tags",
    "problem_age",
]
DAY = pd.Timedelta(days=1)


def _numbered(events: pd.DataFrame, by: list[str], time: str) -> pd.DataFrame:
    """Sort events by time and number them 1, 2, 3, ... within each `by` group."""
    events = events.sort_values(time, kind="stable")
    return events.assign(k=events.groupby(by).cumcount() + 1)


def _asof(
    queries: pd.DataFrame,
    events: pd.DataFrame,
    by: list[str],
    time: str,
    cols: list[str],
) -> pd.DataFrame:
    """For each query row, `cols` of the last event with the same `by` keys whose
    `time` is strictly before the query's T. NaN if there is none."""
    q = queries[by + [T]].reset_index(names="_row").sort_values(T, kind="stable")
    ev = events[by + [time] + cols].sort_values(time, kind="stable")
    m = pd.merge_asof(q, ev, left_on=T, right_on=time, by=by, allow_exact_matches=False)
    return m.set_index("_row")[cols].reindex(queries.index)


def _known_rate(df: pd.DataFrame, by: list[str]) -> tuple[pd.Series, pd.Series]:
    """For each row: how many earlier attempts with the same `by` keys already have
    a known label, and their smoothed solve rate (s + 1) / (n + 2). The label of an
    attempt at t' is known at t' + HORIZON, so only those before t are counted."""
    ev = df[by + [T, "solved_at"]].assign(known_at=df[T] + HORIZON)
    ev = ev.assign(y=(ev["solved_at"] <= ev["known_at"]).astype("float64"))
    ev = ev.sort_values("known_at", kind="stable")
    g = ev.groupby(by)
    ev = ev.assign(n=g.cumcount() + 1, s=g["y"].cumsum())
    r = _asof(df, ev, by, "known_at", ["n", "s"])
    n, s = r["n"].fillna(0), r["s"].fillna(0)
    return n, (s + 1) / (n + 2)


def _count_before(df: pd.DataFrame, time: str, window: pd.Timedelta) -> pd.Series:
    """For each row: the rows of the same handle whose `time` is in [t - window, t)."""
    start = pd.Timestamp("2000-01-01", tz="UTC")
    q_all = ((df[T] - start) / DAY).to_numpy()
    e_all = ((df[time] - start) / DAY).to_numpy()
    w = window / DAY
    out = np.zeros(len(df), dtype="int64")
    for rows in df.groupby("handle").indices.values():
        e = np.sort(e_all[rows][~np.isnan(e_all[rows])])
        q = q_all[rows]
        out[rows] = np.searchsorted(e, q, "left") - np.searchsorted(e, q - w, "left")
    return pd.Series(out, index=df.index)


def build_features(
    attempts: pd.DataFrame, problems: pd.DataFrame, rating_history: pd.DataFrame
) -> pd.DataFrame:
    """Return `attempts` with the FEATURES columns added. Each feature of a row
    uses only events strictly before the row's first_attempted_at."""

    temp_problems = problems.set_index("id")[["rating", "tags"]]
    temp_problems = temp_problems.rename(columns={"rating": "problem_rating"})
    df = attempts.join(temp_problems, on="problem_id")

    contests = _numbered(rating_history, ["handle"], "changed_at")
    r = _asof(df, contests, ["handle"], "changed_at", ["new_rating", "k"])
    df["user_rating"] = r["new_rating"]
    df["n_contests"] = r["k"].fillna(0).astype("int64")
    df["gap"] = df["problem_rating"] - df["user_rating"]

    solves = df.loc[df["solved_at"].notna(), ["handle", "solved_at"]]
    solves = solves.assign(last_solve=solves["solved_at"])
    last = _asof(df, solves, ["handle"], "solved_at", ["last_solve"])["last_solve"]
    df["days_since_solve"] = (df[T] - last) / pd.Timedelta(days=1)

    df["special"] = df["tags"].map(lambda tags: SPECIAL in tags)
    per_tag = df[["handle", T, "solved_at", "tags"]].explode("tags")
    per_tag = per_tag.rename(columns={"tags": "tag"}).reset_index(names="row")
    per_tag = per_tag[per_tag["tag"].notna() & (per_tag["tag"] != SPECIAL)]
    by = ["handle", "tag"]

    tried = _numbered(per_tag, by, T)
    solved = _numbered(per_tag[per_tag["solved_at"].notna()], by, "solved_at")

    n = _asof(per_tag, tried, by, T, ["k"])["k"].fillna(0)
    s = _asof(per_tag, solved, by, "solved_at", ["k"])["k"].fillna(0)
    per_tag = per_tag.assign(n=n, rate=(s + 1) / (n + 2))
    agg = per_tag.groupby("row").agg(
        tag_n=("n", "mean"), tag_rate=("rate", "mean"), tag_rate_min=("rate", "min")
    )
    df = df.join(agg)
    df = df.fillna({"tag_n": 0.0, "tag_rate": 0.5, "tag_rate_min": 0.5})

    df["user_known_n"], df["user_rate"] = _known_rate(df, ["handle"])
    df["band"] = (df["problem_rating"] // 200).fillna(-1).astype("int64")
    df["band_n"], df["band_rate"] = _known_rate(df, ["handle", "band"])
    df = df.drop(columns="band")

    df["att_7d"] = _count_before(df, T, 7 * DAY)
    df["att_30d"] = _count_before(df, T, 30 * DAY)
    df["solves_30d"] = _count_before(df, "solved_at", 30 * DAY)

    rh = rating_history.sort_values("changed_at", kind="stable")
    rh = rh.assign(
        delta=(rh["new_rating"] - rh["old_rating"]).where(rh["old_rating"] > 0),
        peak=rh.groupby("handle")["new_rating"].cummax(),
    )
    r = _asof(df, rh, ["handle"], "changed_at", ["delta", "peak"])
    df["last_delta"] = r["delta"]
    df["peak_gap"] = r["peak"] - df["user_rating"]

    first = df["problem_id"].map(problems.set_index("id")["idx"]).str[0]
    first = first.where(first.str.isalpha())  # contest 921 uses 01, 02, ...
    df["letter"] = first.map(ord, na_action="ignore").astype("float64") - ord("A")
    df["n_tags"] = df["tags"].map(lambda tags: sum(t != SPECIAL for t in tags))
    first_seen = df.groupby("problem_id")[T].transform("min")
    df["problem_age"] = (df[T] - first_seen) / DAY
    return df
