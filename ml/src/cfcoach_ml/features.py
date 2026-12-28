import pandas as pd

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
]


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
    return df.fillna({"tag_n": 0.0, "tag_rate": 0.5, "tag_rate_min": 0.5})
