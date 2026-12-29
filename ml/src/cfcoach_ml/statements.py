import pandas as pd
import psycopg

from cfcoach_ml import db

DATASET = "hf://datasets/open-r1/codeforces/data/"
COLUMNS = [
    "id",
    "aliases",
    "description",
    "input_format",
    "output_format",
    "interaction_format",
]


def load_open_r1() -> pd.DataFrame:
    """The text columns of open-r1/codeforces (CC BY 4.0), about 8 MB to download."""
    return pd.read_parquet(DATASET, columns=COLUMNS)


def statement_text(row: pd.Series) -> str | None:
    """Legend + input + output (+ interaction) as one text; None without a legend."""
    if pd.isna(row["description"]):
        return None
    parts = [row["description"]]
    for title, col in [
        ("Input", "input_format"),
        ("Output", "output_format"),
        ("Interaction", "interaction_format"),
    ]:
        if pd.notna(row[col]):
            parts.append(f"{title}\n{row[col]}")
    return "\n\n".join(parts)


def statement_map(cf: pd.DataFrame) -> dict[str, str]:
    """Problem id ("2063A") -> statement, for each row's id and its aliases."""
    out = {}
    texts = cf.apply(statement_text, axis=1)
    for pid, aliases, text in zip(cf["id"], cf["aliases"], texts):
        if pd.isna(text):
            continue
        others = list(aliases) if aliases is not None else []
        for key in [pid, *others]:
            out.setdefault(key.replace("/", ""), text)
    return out


def problem_text(
    name: str, tags: list[str], rating: float, statement: str | None
) -> str:
    """The text to embed (T2.11): the statement, or name + tags + rating."""
    if pd.notna(statement):
        return statement
    shown = "unrated" if pd.isna(rating) else str(int(rating))
    return f"{name}. Tags: {', '.join(tags) or 'none'}. Rating: {shown}."


def write_statements(conn: psycopg.Connection, statements: dict[str, str]) -> None:
    """Set problems.statement for every id in `statements`."""
    with conn.cursor() as cur:
        cur.executemany(
            "UPDATE problems SET statement = %s WHERE id = %s",
            [(text, pid) for pid, text in statements.items()],
        )


def main() -> None:
    problems = db.load_problems()
    statements = statement_map(load_open_r1())
    found = {pid: statements[pid] for pid in problems["id"] if pid in statements}
    with db.connect() as conn:
        write_statements(conn, found)
        with conn.cursor() as cur:
            cur.execute(
                "SELECT avg((p.statement IS NOT NULL)::int) FROM attempts a "
                "JOIN problems p ON p.id = a.problem_id"
            )
            attempt_share = float(cur.fetchone()[0])
    old = problems["contest_id"] <= 2067  # the dataset's last contest
    matched = problems["id"].isin(found)
    print(f"problems: {len(problems)}, matched: {matched.sum()} ({matched.mean():.1%})")
    print(f"contests up to 2067: {matched[old].mean():.1%} of {old.sum()}")
    print(f"contests after 2067: {matched[~old].mean():.1%} of {(~old).sum()}")
    print(f"attempts whose problem has a statement: {attempt_share:.1%}")


if __name__ == "__main__":
    main()
