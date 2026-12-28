import pandas as pd

HORIZON = pd.Timedelta(days=7)


def add_label(attempts: pd.DataFrame, horizon: pd.Timedelta = HORIZON) -> pd.DataFrame:
    """Return a copy with y = 1 if the problem was solved within `horizon`."""
    delay = attempts["solved_at"] - attempts["first_attempted_at"]
    return attempts.assign(y=(delay <= horizon).astype("int8"))
