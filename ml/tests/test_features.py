import numpy as np
import pandas as pd
import pytest

from cfcoach_ml.features import FEATURES, build_features

T = "first_attempted_at"
TAGS = ["dp", "greedy", "math", "graphs", "strings"]


def ts(values):
    return pd.to_datetime(values, utc=True)


def approx(values):
    """Equal to 3 decimals; NaN equals NaN."""
    return pytest.approx(values, abs=1e-3, nan_ok=True)


def fake_tables(seed: int = 0):
    """Four users, 200 problems and monthly contests in 2025, with the ties
    that matter: first-try solves (solved_at == t), and one attempt in the
    same second as the user's rating change."""
    rng = np.random.default_rng(seed)
    n_problems = 200
    tags = [
        list(rng.choice(TAGS, size=rng.integers(1, 4), replace=False))
        for _ in range(n_problems)
    ]
    tags[0], tags[1] = [], ["*special", "math"]
    problems = pd.DataFrame(
        {
            "id": [f"{i}A" for i in range(n_problems)],
            "rating": [
                np.nan if i % 25 == 0 else 800.0 + 100 * (i % 20)
                for i in range(n_problems)
            ],
            "tags": tags,
        }
    )

    start = pd.Timestamp("2025-01-01", tz="UTC")
    rows, contests = [], []
    for u in range(4):
        handle = f"user{u}"
        picked = rng.choice(n_problems, size=120, replace=False)
        times = start + pd.to_timedelta(
            np.sort(rng.integers(0, 365 * 24 * 3600, 120)), unit="s"
        )
        for p, t in zip(picked, times):
            kind = rng.random()
            if kind < 0.6:
                solved_at = t  # first-try solve
            elif kind < 0.85:
                solved_at = t + pd.Timedelta(hours=int(rng.integers(1, 24 * 60)))
            else:
                solved_at = pd.NaT
            rows.append((handle, f"{p}A", t, solved_at, int(rng.integers(1, 6))))
        for month in range(1, 13):
            changed_at = pd.Timestamp(f"2025-{month:02d}-15 20:00", tz="UTC")
            contests.append((handle, changed_at, int(1200 + 50 * month + 100 * u)))
    attempts = pd.DataFrame(
        rows, columns=["handle", "problem_id", T, "solved_at", "n_submissions"]
    )
    attempts["solved"] = attempts["solved_at"].notna()
    rating_history = pd.DataFrame(
        contests, columns=["handle", "changed_at", "new_rating"]
    )
    # one rating change in the same second as an attempt of the same user
    rating_history.loc[5, "changed_at"] = attempts.loc[60, T]
    return (
        attempts,
        problems,
        rating_history.sort_values("changed_at", ignore_index=True),
    )


def cut_at(t, attempts, rating_history):
    """The data as it looked at time t: later rows deleted, later solves hidden."""
    a = attempts[attempts[T] <= t]
    late = a["solved_at"] >= t
    a = a.assign(solved_at=a["solved_at"].mask(late), solved=a["solved"] & ~late)
    a = a.drop(columns="n_submissions")  # can't be cut at t, so no feature may use it
    rh = rating_history[rating_history["changed_at"] < t]
    return a, rh


def test_small_example_by_hand():
    """Sample 3 of the T2.3 guide: one user, five attempts, checked by hand."""
    problems = pd.DataFrame(
        {
            "id": ["1A", "2B", "3C", "4D"],
            "rating": [1200.0, 1500.0, None, 800.0],
            "tags": [["dp"], ["dp", "greedy"], ["*special"], []],
        }
    )
    rating_history = pd.DataFrame(
        {
            "handle": ["linh", "linh"],
            "changed_at": ts(["2025-01-05 20:00", "2025-05-01 20:00"]),
            "new_rating": [1300, 1450],
        }
    )
    attempts = pd.DataFrame(
        {
            "handle": ["linh"] * 5,
            "problem_id": ["1A", "2B", "1A", "3C", "4D"],
            T: ts(
                [
                    "2025-01-10 10:00",
                    "2025-03-05 10:00",
                    "2025-06-01 14:05",
                    "2025-06-02 10:00",
                    "2025-01-01 10:00",
                ]
            ),
            "solved_at": ts(
                [
                    "2025-01-10 10:00",
                    "2025-09-01 10:00",
                    "2025-06-01 14:05",
                    None,
                    "2025-01-01 11:00",
                ]
            ),
        }
    )
    f = build_features(attempts, problems, rating_history)

    assert f["user_rating"].tolist() == approx([1300, 1300, 1450, 1450, np.nan])
    assert f["n_contests"].tolist() == [1, 1, 2, 2, 0]
    assert f["gap"].tolist() == approx([-100, 200, -250, np.nan, np.nan])
    assert f["days_since_solve"].tolist() == approx(
        [8.958, 54.0, 142.170, 0.830, np.nan]
    )
    assert f["special"].tolist() == [False, False, False, True, False]
    assert f["tag_n"].tolist() == approx([0, 0.5, 2, 0, 0])
    assert f["tag_rate"].tolist() == approx([0.5, 0.583, 0.5, 0.5, 0.5])
    assert f["tag_rate_min"].tolist() == approx([0.5] * 5)


def test_deleting_the_future_changes_no_feature():
    attempts, problems, rating_history = fake_tables()
    full = build_features(attempts, problems, rating_history)

    # times where something happens exactly at t
    first_try = attempts.loc[attempts["solved_at"] == attempts[T], T]
    same = attempts.merge(
        rating_history, left_on=["handle", T], right_on=["handle", "changed_at"]
    )
    assert len(same) == 1
    times = list(first_try.quantile([0.3, 0.6, 0.9], interpolation="lower")) + [
        same[T].iloc[0]
    ]
    for t in times:
        a, rh = cut_at(t, attempts, rating_history)
        past = build_features(a, problems, rh)
        pd.testing.assert_frame_equal(
            past[FEATURES], full.loc[past.index, FEATURES], obj=f"features at {t}"
        )
