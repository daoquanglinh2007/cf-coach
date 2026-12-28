import os

import pandas as pd
import psycopg


def connect() -> psycopg.Connection:
    url = os.environ.get("DATABASE_URL")
    if not url:
        raise RuntimeError(
            "DATABASE_URL is not set: run with `uv run --env-file ../.env ...` "
            "from ml/ (or through make, which loads .env)"
        )
    return psycopg.connect(url)


def _query(sql: str, time_cols: tuple[str, ...] = ()) -> pd.DataFrame:
    """Run a SELECT and return a DataFrame, with time_cols converted to UTC."""
    with connect() as conn, conn.cursor() as cur:
        cur.execute(sql)
        rows = cur.fetchall()
        names = [col.name for col in cur.description]
    df = pd.DataFrame(rows, columns=names)
    for col in time_cols:
        df[col] = df[col].dt.tz_convert("UTC")
    return df


def load_attempts() -> pd.DataFrame:
    """One row per (handle, problem), skipping attempts still being judged."""
    return _query(
        """
        SELECT a.handle, a.problem_id, a.solved, a.n_submissions,
               a.first_attempted_at, a.solved_at
        FROM attempts a
        WHERE NOT EXISTS (
            SELECT 1 FROM submissions s
            WHERE s.handle = a.handle
              AND s.problem_id = a.problem_id
              AND (s.verdict IS NULL OR s.verdict IN ('TESTING', 'SUBMITTED'))
        )
        """,
        time_cols=("first_attempted_at", "solved_at"),
    )


def load_problems() -> pd.DataFrame:
    """One row per problem; rating is NaN when unrated."""
    return _query("SELECT id, contest_id, idx, name, rating, tags FROM problems")


def load_rating_history() -> pd.DataFrame:
    """One row per (handle, rated contest)."""
    return _query(
        "SELECT handle, contest_id, old_rating, new_rating, changed_at FROM rating_history",
        time_cols=("changed_at",),
    )


def load_users() -> pd.DataFrame:
    """One row per user; rating is a snapshot, not a model feature."""
    return _query("SELECT handle, rating, max_rating FROM users")
