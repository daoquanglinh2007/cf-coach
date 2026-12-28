import pandas as pd

from cfcoach_ml.labels import HORIZON

TRAIN_END = pd.Timestamp("2026-06-22", tz="UTC")
VAL_END = pd.Timestamp("2026-10-07", tz="UTC")
# The earliest "last sync" over all users
DATA_END = pd.Timestamp("2026-12-25 07:00", tz="UTC")


def cut_dates(
    times: pd.Series, fracs: tuple[float, ...] = (0.8, 0.9)
) -> list[pd.Timestamp]:
    """The days when each fraction of `times` has passed, rounded down to midnight."""
    return [times.quantile(f).floor("D") for f in fracs]


def time_split(
    df: pd.DataFrame,
    train_end: pd.Timestamp = TRAIN_END,
    val_end: pd.Timestamp = VAL_END,
    data_end: pd.Timestamp = DATA_END,
    horizon: pd.Timedelta = HORIZON,
    time_col: str = "first_attempted_at",
) -> tuple[pd.DataFrame, pd.DataFrame, pd.DataFrame]:
    """Split by time into (train, val, test).

    A row is kept only if its label window [t, t + horizon] ends before the
    next boundary, so no label depends on what happens in a later part.
    """
    if not train_end < val_end < data_end:
        raise ValueError("need train_end < val_end < data_end")
    t = df[time_col]
    train = df[t < train_end - horizon]
    val = df[(t >= train_end) & (t < val_end - horizon)]
    test = df[(t >= val_end) & (t < data_end - horizon)]
    return train, val, test
