import os

import pandas as pd
import psycopg


def database_url() -> str:
    url = os.environ.get("DATABASE_URL")
    if not url:
        raise RuntimeError(
            "DATABASE_URL is not set: run with `uv run --env-file ../.env ...` "
            "from ml/ (or through make, which loads .env)"
        )
    return url


def connect() -> psycopg.Connection:
    return psycopg.connect(database_url())


def _fetch(
    conn: psycopg.Connection,
    sql: str,
    params: tuple = (),
    time_cols: tuple[str, ...] = (),
) -> pd.DataFrame:
    """Run a SELECT on conn and return a DataFrame, with time_cols in UTC."""
    with conn.cursor() as cur:
        cur.execute(sql, params)
        rows = cur.fetchall()
        names = [col.name for col in cur.description]
    df = pd.DataFrame(rows, columns=names)
    for col in time_cols:
        df[col] = pd.to_datetime(df[col], utc=True)  # also works with 0 rows
    return df


def _query(sql: str, time_cols: tuple[str, ...] = ()) -> pd.DataFrame:
    """_fetch on a new connection."""
    with connect() as conn:
        return _fetch(conn, sql, time_cols=time_cols)


# Skips attempts still being judged.
ATTEMPTS = """
    SELECT a.handle, a.problem_id, a.solved, a.n_submissions,
           a.first_attempted_at, a.solved_at
    FROM attempts a
    WHERE NOT EXISTS (
        SELECT 1 FROM submissions s
        WHERE s.handle = a.handle
          AND s.problem_id = a.problem_id
          AND (s.verdict IS NULL OR s.verdict IN ('TESTING', 'SUBMITTED'))
    )
"""
ATTEMPT_TIMES = ("first_attempted_at", "solved_at")
# The types of a non-empty result, so that a user with no attempts works too
ATTEMPT_DTYPES = {
    "handle": "str",
    "problem_id": "str",
    "solved": "bool",
    "n_submissions": "int64",
    "first_attempted_at": "datetime64[us, UTC]",
    "solved_at": "datetime64[us, UTC]",
}
RATING_HISTORY = """
    SELECT handle, contest_id, old_rating, new_rating, changed_at
    FROM rating_history
"""


def load_attempts() -> pd.DataFrame:
    """One row per (handle, problem), skipping attempts still being judged."""
    return _query(ATTEMPTS, time_cols=ATTEMPT_TIMES)


def load_problems() -> pd.DataFrame:
    """One row per problem; rating is NaN when unrated."""
    return _query("SELECT id, contest_id, idx, name, rating, tags FROM problems")


def load_rating_history() -> pd.DataFrame:
    """One row per (handle, rated contest)."""
    return _query(RATING_HISTORY, time_cols=("changed_at",))


def load_users() -> pd.DataFrame:
    """One row per user; rating is a snapshot, not a model feature."""
    return _query("SELECT handle, rating, max_rating FROM users")


def load_first_seen() -> pd.Series:
    """problem_id -> the first first_attempted_at of anyone (feature problem_age)."""
    df = _query(
        "SELECT problem_id, min(first_attempted_at) AS first_seen "
        "FROM attempts GROUP BY problem_id",
        time_cols=("first_seen",),
    )
    return df.set_index("problem_id")["first_seen"]


def user_exists(conn: psycopg.Connection, handle: str) -> bool:
    with conn.cursor() as cur:
        cur.execute("SELECT 1 FROM users WHERE handle = %s", (handle,))
        return cur.fetchone() is not None


def load_user_attempts(conn: psycopg.Connection, handle: str) -> pd.DataFrame:
    """load_attempts() for one user."""
    df = _fetch(conn, ATTEMPTS + " AND a.handle = %s", (handle,), ATTEMPT_TIMES)
    return df.astype(ATTEMPT_DTYPES)


def load_user_rating_history(conn: psycopg.Connection, handle: str) -> pd.DataFrame:
    """load_rating_history() for one user."""
    return _fetch(
        conn, RATING_HISTORY + " WHERE handle = %s", (handle,), ("changed_at",)
    )
