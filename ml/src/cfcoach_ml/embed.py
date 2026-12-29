import numpy as np
import pandas as pd
import psycopg
from sentence_transformers import SentenceTransformer

from cfcoach_ml import db
from cfcoach_ml.statements import problem_text

MODEL = "sentence-transformers/all-MiniLM-L6-v2"
CHECK_IDS = ["4A", "1A", "20C", "1324D", "2276A"]


def load_texts() -> pd.DataFrame:
    """One row per problem: id, name, rating, and the text to embed."""
    df = db._query("SELECT id, name, tags, rating, statement FROM problems ORDER BY id")
    df["text"] = [
        problem_text(name, tags, rating, statement)
        for name, tags, rating, statement in zip(
            df["name"], df["tags"], df["rating"], df["statement"]
        )
    ]
    return df


def embed(model: SentenceTransformer, texts: list[str]) -> np.ndarray:
    """One normalized 384-number vector per text (float32)."""
    return model.encode(
        texts, batch_size=64, normalize_embeddings=True, show_progress_bar=True
    )


def to_pgvector(vec: np.ndarray) -> str:
    """[0.1, -0.2] -> "[0.1,-0.2]", the text form that pgvector reads."""
    return "[" + ",".join(str(x) for x in vec.tolist()) + "]"


def write_embeddings(
    conn: psycopg.Connection, ids: list[str], vecs: np.ndarray
) -> None:
    """Set problems.embedding for every id."""
    with conn.cursor() as cur:
        cur.executemany(
            "UPDATE problems SET embedding = %s::vector WHERE id = %s",
            [(to_pgvector(vec), pid) for pid, vec in zip(ids, vecs)],
        )


def neighbours(conn: psycopg.Connection, pid: str, k: int = 5) -> pd.DataFrame:
    """The k problems closest to `pid`, by cosine distance (<=>)."""
    with conn.cursor() as cur:
        cur.execute(
            """
            SELECT id, name, rating,
                   embedding <=> (SELECT embedding FROM problems WHERE id = %(pid)s)
                     AS distance
            FROM problems
            WHERE id <> %(pid)s
            ORDER BY distance
            LIMIT %(k)s
            """,
            {"pid": pid, "k": k},
        )
        rows = cur.fetchall()
    return pd.DataFrame(rows, columns=["id", "name", "rating", "distance"])


def main() -> None:
    df = load_texts()
    model = SentenceTransformer(MODEL)
    vecs = embed(model, df["text"].tolist())
    with db.connect() as conn:
        write_embeddings(conn, df["id"].tolist(), vecs)
        for pid in CHECK_IDS:
            name = df.loc[df["id"] == pid, "name"].item()
            print(f"\n{pid} {name}")
            print(neighbours(conn, pid).to_string(index=False))


if __name__ == "__main__":
    main()
