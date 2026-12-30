import numpy as np
import pandas as pd

from cfcoach_ml.features import FEATURES
from cfcoach_ml.recommend import (
    candidates,
    current_rating,
    features_now,
    pick,
    recommend,
    weak_tags,
)

NOW = pd.Timestamp("2026-12-01", tz="UTC")
H = "alice"


def utc(s: str) -> pd.Timestamp:
    return pd.Timestamp(s, tz="UTC")


def make_problems() -> pd.DataFrame:
    rows = [  # id, rating, tags
        ("100A", 1300, ["math"]),
        ("100B", 1500, ["dp"]),
        ("100C", 1600, ["dp", "greedy"]),
        ("100D", 1700, ["dp"]),
        ("100E", 1800, ["dp"]),
        ("100F", 1900, ["greedy"]),
        ("100G", 2100, ["graphs"]),
        ("100H", 1600, ["*special"]),
        ("100I", None, ["math"]),
        ("101A", 1500, ["greedy"]),
        ("101B", 1600, ["dp"]),
    ]
    rows += [(f"20{i}A", 1200, ["dp"]) for i in range(5)]
    rows += [(f"21{i}A", 1200, ["greedy"]) for i in range(5)]
    rows += [(f"22{i}A", 1200, ["math"]) for i in range(4)]
    p = pd.DataFrame(rows, columns=["id", "rating", "tags"])
    p["contest_id"] = p["id"].str[:-1].astype(int)
    p["idx"] = p["id"].str[-1]
    p["name"] = "p" + p["id"]
    return p


def make_attempts() -> pd.DataFrame:
    rows = [("101A", "2026-11-10", "2026-11-10"), ("101B", "2026-11-11", None)]
    rows += [  # dp: 2 of 5 solved
        (f"20{i}A", f"2026-10-0{i + 1}", "2026-10-02" if i < 2 else None)
        for i in range(5)
    ]
    rows += [(f"21{i}A", f"2026-10-1{i}", f"2026-10-1{i}") for i in range(5)]
    rows += [(f"22{i}A", f"2026-10-2{i}", None) for i in range(4)]
    rows += [("100B", "2026-12-05", "2026-12-05")]  # after NOW: must be ignored
    a = pd.DataFrame(rows, columns=["problem_id", "first_attempted_at", "solved_at"])
    a["first_attempted_at"] = pd.to_datetime(a["first_attempted_at"], utc=True)
    a["solved_at"] = pd.to_datetime(a["solved_at"], utc=True)
    a.insert(0, "handle", H)
    a["solved"] = a["solved_at"].notna()
    a["n_submissions"] = 1
    return a


def make_rating_history() -> pd.DataFrame:
    return pd.DataFrame(
        {
            "handle": H,
            "contest_id": [1, 2, 3],
            "old_rating": [0, 1500, 1600],
            "new_rating": [1500, 1600, 1900],
            "changed_at": [utc("2026-01-10"), utc("2026-11-01"), utc("2026-12-10")],
        }
    )


FIRST_SEEN = pd.Series({"100C": utc("2026-11-21")})  # someone tried 100C 10 days ago


def test_current_rating_ignores_future_contests():
    assert current_rating(make_rating_history(), NOW) == 1600.0
    assert current_rating(make_rating_history(), utc("2026-01-01")) is None


def past_attempts() -> pd.DataFrame:
    a = make_attempts()
    return a[a["first_attempted_at"] < NOW]


def test_candidates():
    p, a = make_problems(), past_attempts()
    expected = ["100B", "100C", "100D", "100E", "100F"]
    assert candidates(p, a, 1600.0)["id"].tolist() == expected
    assert candidates(p, a, 1600.0, ["greedy"])["id"].tolist() == ["100C", "100F"]


def test_weak_tags():
    # overall: 8 of 16 solved. dp: 2 of 6 (weak); greedy: 6 of 6 (above
    # overall, not weak); math: 4 tries, fewer than 5
    assert weak_tags(past_attempts(), make_problems()) == {"dp": 2 / 6}


def test_weak_tags_skips_a_tag_that_rounds_to_the_overall_rate():
    # dp 299 of 300 (99.7% -> "100%"), greedy 200 of 200: overall 99.8% -> 100%
    tags = [["dp"]] * 300 + [["greedy"]] * 200
    p = pd.DataFrame({"id": [f"{i + 1}A" for i in range(500)], "tags": tags})
    a = pd.DataFrame({"problem_id": p["id"], "solved": [False] + [True] * 499})
    assert weak_tags(a, p) == {}


def test_features_now_candidates_do_not_see_each_other():
    a, p, rh = make_attempts(), make_problems(), make_rating_history()
    c = p[p["id"].isin(["100C", "100D"])]
    two = features_now(a, p, rh, FIRST_SEEN, c, H, NOW)
    one = features_now(a, p, rh, FIRST_SEEN, c.iloc[:1], H, NOW)
    pd.testing.assert_frame_equal(two.loc[:0, FEATURES], one[FEATURES])
    assert two["user_rating"].tolist() == [1600.0, 1600.0]
    assert two["problem_age"].tolist() == [10.0, 0.0]


def test_pick_caps_each_tag():
    s = pd.DataFrame(
        {
            "id": ["1A", "2A", "3A", "4A", "5A"],
            "rating": 1700.0,
            "tags": [["dp"], ["dp"], ["dp"], ["dp"], ["math"]],
            "p": [0.95, 0.94, 0.93, 0.92, 0.99],
        }
    )
    got = pick(s, {"dp": 0.5}, 1600.0, count=10, lo=0.9, hi=0.96, per_tag=3)
    assert [r["problem_id"] for r in got] == ["1A", "2A", "3A"]
    assert got[0]["reason"] == "Weak tag: dp (50% solve rate)"


def test_recommend_synthetic_user():
    p_by_id = {"100B": 0.95, "100C": 0.93, "100D": 0.91, "100E": 0.89, "100F": 0.87}

    def score(f: pd.DataFrame) -> np.ndarray:
        return f["problem_id"].map(p_by_id).to_numpy()

    a, p, rh = make_attempts(), make_problems(), make_rating_history()
    got = recommend(H, a, p, rh, FIRST_SEEN, score, NOW, count=5)
    # band = quantiles 0.2 and 0.6 of the 5 p values = 0.886 .. 0.918
    assert [r["problem_id"] for r in got] == ["100D", "100E"]
    assert got[0]["reason"] == "Weak tag: dp (33% solve rate)"


def test_weak_tags_of_a_user_with_no_attempts():
    assert weak_tags(make_attempts().iloc[:0], make_problems()) == {}
