import os

import pandas as pd
import pytest

from cfcoach_ml.labels import HORIZON, add_label
from cfcoach_ml.split import DATA_END, TRAIN_END, VAL_END, cut_dates, time_split

pytestmark = pytest.mark.skipif(
    "DATABASE_URL" not in os.environ, reason="needs the database"
)


@pytest.fixture(scope="module")
def attempts() -> pd.DataFrame:
    from cfcoach_ml import db

    return add_label(db.load_attempts())


@pytest.fixture(scope="module")
def parts(attempts):
    return time_split(attempts)


def test_parts_are_in_time_order(parts):
    train, val, test = parts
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
    assert in_gap.all()
    assert len(t) / len(attempts) < 0.03


def test_shares_are_about_80_10_10(parts):
    n = sum(len(p) for p in parts)
    train, val, test = (len(p) / n for p in parts)
    assert train == pytest.approx(0.8, abs=0.02)
    assert val == pytest.approx(0.1, abs=0.01)
    assert test == pytest.approx(0.1, abs=0.01)


def test_frozen_dates_match_the_data(attempts):
    assert cut_dates(attempts["first_attempted_at"]) == [TRAIN_END, VAL_END]


def test_label(attempts):
    assert attempts["y"].isin([0, 1]).all()
    assert attempts.loc[attempts["y"] == 1, "solved"].all()
    assert attempts["y"].mean() == pytest.approx(0.938, abs=0.005)


def test_add_label_does_not_change_its_input(attempts):
    df = attempts.drop(columns="y")
    add_label(df)
    assert "y" not in df.columns


def test_dates_in_the_wrong_order_raise(attempts):
    with pytest.raises(ValueError):
        time_split(attempts, VAL_END, TRAIN_END)
