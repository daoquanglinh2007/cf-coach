import os

import pandas as pd
import pytest

from cfcoach_ml.features import FEATURES, build_features
from cfcoach_ml.split import TRAIN_END

pytestmark = pytest.mark.skipif(
    "DATABASE_URL" not in os.environ, reason="needs the database"
)

T = "first_attempted_at"


def cut_at(t, attempts, rating_history):
    """The data as it looked at time t: later rows deleted, later solves hidden."""
    a = attempts[attempts[T] <= t]
    late = a["solved_at"] >= t
    a = a.assign(solved_at=a["solved_at"].mask(late), solved=a["solved"] & ~late)
    a = a.drop(columns="n_submissions")  # can't be cut at t, so no feature may use it
    rh = rating_history[rating_history["changed_at"] < t]
    return a, rh


def test_deleting_the_future_changes_no_feature():
    from cfcoach_ml import db

    attempts = db.load_attempts()
    problems = db.load_problems()
    rating_history = db.load_rating_history()
    full = build_features(attempts, problems, rating_history)

    # two times where something happens exactly at t
    first_try = attempts.loc[attempts["solved_at"] == attempts[T], T]
    same = attempts.merge(
        rating_history, left_on=["handle", T], right_on=["handle", "changed_at"]
    )
    for t in [first_try[first_try >= TRAIN_END].min(), same[T].min()]:
        a, rh = cut_at(t, attempts, rating_history)
        past = build_features(a, problems, rh)
        pd.testing.assert_frame_equal(
            past[FEATURES], full.loc[past.index, FEATURES], obj=f"features at {t}"
        )
