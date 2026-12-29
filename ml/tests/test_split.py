import numpy as np
import pandas as pd
import pytest

from cfcoach_ml.labels import HORIZON, add_label
from cfcoach_ml.split import DATA_END, TRAIN_END, VAL_END, cut_dates, time_split

LINES = [TRAIN_END - HORIZON, TRAIN_END, VAL_END - HORIZON, VAL_END, DATA_END - HORIZON]


def fake_attempts(n: int = 5_000, seed: int = 0) -> pd.DataFrame:
    """Random attempts in 2026, plus two rows exactly on each line of the split."""
    rng = np.random.default_rng(seed)
    seconds = rng.integers(0, 365 * 24 * 3600, size=n)
    t = pd.Timestamp("2026-01-01", tz="UTC") + pd.to_timedelta(seconds, unit="s")
    t = t.append(pd.DatetimeIndex(LINES * 2))
    delay = pd.to_timedelta(rng.integers(0, 14 * 24 * 3600, size=len(t)), unit="s")
    solved = rng.random(len(t)) < 0.9
    return pd.DataFrame(
        {
            "handle": [f"user{i % 50}" for i in range(len(t))],
            "problem_id": [f"{i}A" for i in range(len(t))],
            "first_attempted_at": t,
            "solved_at": (t + delay).where(solved),
            "solved": solved,
        }
    )


@pytest.fixture(scope="module")
def attempts() -> pd.DataFrame:
    return add_label(fake_attempts())


@pytest.fixture(scope="module")
def parts(attempts):
    return time_split(attempts)


def test_parts_are_in_time_order(parts):
    train, val, test = parts
    assert len(train) and len(val) and len(test)
    assert train["first_attempted_at"].max() < val["first_attempted_at"].min()
    assert val["first_attempted_at"].max() < test["first_attempted_at"].min()


def test_parts_stay_inside_their_dates(parts):
    train, val, test = parts
    assert train["first_attempted_at"].max() < TRAIN_END - HORIZON
    assert val["first_attempted_at"].min() >= TRAIN_END
    assert val["first_attempted_at"].max() < VAL_END - HORIZON
    assert test["first_attempted_at"].min() >= VAL_END
    assert test["first_attempted_at"].max() < DATA_END - HORIZON


def test_no_attempt_is_in_two_parts(parts):
    kept = pd.concat(parts)
    assert not kept.duplicated(subset=["handle", "problem_id"]).any()


def test_only_rows_in_the_gaps_are_dropped(attempts, parts):
    kept = pd.concat(parts).index
    t = attempts.loc[attempts.index.difference(kept), "first_attempted_at"]
    in_gap = (
        t.between(TRAIN_END - HORIZON, TRAIN_END, inclusive="left")
        | t.between(VAL_END - HORIZON, VAL_END, inclusive="left")
        | (t >= DATA_END - HORIZON)
    )
    assert len(t) and in_gap.all()


def test_rows_on_a_line_go_to_the_later_part(parts):
    _, val, test = parts
    assert (val["first_attempted_at"] == TRAIN_END).sum() == 2
    assert (test["first_attempted_at"] == VAL_END).sum() == 2


def test_cut_dates_give_80_10_10():
    t = fake_attempts(100_000)["first_attempted_at"]
    c1, c2 = cut_dates(t)
    assert c1 == c1.floor("D") and c2 == c2.floor("D") and c1 < c2
    assert (t < c1).mean() == pytest.approx(0.8, abs=0.01)
    assert (t < c2).mean() == pytest.approx(0.9, abs=0.01)


def test_label():
    t0 = pd.Timestamp("2026-01-01 10:00", tz="UTC")
    df = pd.DataFrame(
        {
            "first_attempted_at": [t0] * 5,
            "solved_at": [
                t0 + pd.Timedelta(days=3),
                t0 + pd.Timedelta(days=7),
                t0 + pd.Timedelta(days=7, seconds=1),
                pd.NaT,
                t0,
            ],
        }
    )
    assert add_label(df)["y"].tolist() == [1, 1, 0, 0, 1]


def test_add_label_does_not_change_its_input(attempts):
    df = attempts.drop(columns="y")
    add_label(df)
    assert "y" not in df.columns


def test_dates_in_the_wrong_order_raise(attempts):
    with pytest.raises(ValueError):
        time_split(attempts, VAL_END, TRAIN_END)
