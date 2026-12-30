import hashlib
import logging
import os
import re
import signal
import time
from concurrent import futures

import grpc
import pandas as pd
import psycopg
from grpc_health.v1 import health, health_pb2, health_pb2_grpc
from grpc_reflection.v1alpha import reflection
from psycopg_pool import ConnectionPool

from cfcoach_ml import db
from cfcoach_ml.baselines import ARTIFACTS
from cfcoach_ml.recommend import Scorer, current_rating, features_now, recommend
from coach.v1 import coach_pb2, coach_pb2_grpc

log = logging.getLogger("cfcoach_ml.serve")

SERVICE = coach_pb2.DESCRIPTOR.services_by_name["CoachService"].full_name
HANDLE = re.compile(r"^[a-z0-9_.-]{1,24}$")
DEFAULT_COUNT = 10
MAX_COUNT = 50
MAX_IDS = 500


class CoachServicer(coach_pb2_grpc.CoachServiceServicer):
    """CoachService. Data that is the same for every user is loaded once and
    passed in; each call reads only one user's rows from the pool."""

    def __init__(
        self,
        pool: ConnectionPool,
        problems: pd.DataFrame,
        first_seen: pd.Series,
        score: Scorer,
        model_version: str,
    ) -> None:
        self.pool = pool
        self.problems = problems
        self.first_seen = first_seen
        self.score = score
        self.model_version = model_version

    def _load_user(
        self, raw_handle: str, context: grpc.ServicerContext
    ) -> tuple[str, pd.DataFrame, pd.DataFrame, pd.Timestamp]:
        """The handle (lowercase), its attempts and rating history, and now.
        Ends the call with an error code if something is wrong."""
        handle = raw_handle.strip().lower()
        if not HANDLE.fullmatch(handle):
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "bad handle")
        try:
            with self.pool.connection() as conn:
                if not db.user_exists(conn, handle):
                    context.abort(
                        grpc.StatusCode.NOT_FOUND, "unknown handle: sync it first"
                    )
                attempts = db.load_user_attempts(conn, handle)
                rating_history = db.load_user_rating_history(conn, handle)
        except psycopg.Error as e:
            log.error("database error for %s: %s", handle, e)
            context.abort(grpc.StatusCode.UNAVAILABLE, "database error")
        now = pd.Timestamp.now(tz="UTC")
        if current_rating(rating_history, now) is None:
            context.abort(grpc.StatusCode.FAILED_PRECONDITION, "no rated contest yet")
        return handle, attempts, rating_history, now

    def Recommend(self, request, context):
        start = time.perf_counter()
        count = request.count or DEFAULT_COUNT
        if not 1 <= count <= MAX_COUNT:
            context.abort(
                grpc.StatusCode.INVALID_ARGUMENT, f"count must be 1..{MAX_COUNT}"
            )
        handle, attempts, rating_history, now = self._load_user(request.handle, context)
        items = recommend(
            handle,
            attempts,
            self.problems,
            rating_history,
            self.first_seen,
            self.score,
            now,
            count=count,
            tags=list(request.tags),
        )
        log.info(
            "Recommend %s count=%d tags=%s -> %d items in %.0f ms",
            handle,
            count,
            list(request.tags),
            len(items),
            1000 * (time.perf_counter() - start),
        )
        return coach_pb2.RecommendResponse(
            items=[coach_pb2.Recommendation(**item) for item in items],
            model_version=self.model_version,
        )

    def PredictSolve(self, request, context):
        start = time.perf_counter()
        if len(request.problem_ids) > MAX_IDS:
            context.abort(
                grpc.StatusCode.INVALID_ARGUMENT, f"at most {MAX_IDS} problem_ids"
            )
        handle, attempts, rating_history, now = self._load_user(request.handle, context)
        # unknown and unrated problems get no number (T2.7)
        p = self.problems
        rated = p[p["id"].isin(list(request.problem_ids)) & p["rating"].notna()]
        p_solve = {}
        if not rated.empty:
            f = features_now(
                attempts, p, rating_history, self.first_seen, rated, handle, now
            )
            p_solve = dict(zip(f["problem_id"], self.score(f).tolist()))
        log.info(
            "PredictSolve %s %d ids -> %d in %.0f ms",
            handle,
            len(request.problem_ids),
            len(p_solve),
            1000 * (time.perf_counter() - start),
        )
        return coach_pb2.PredictSolveResponse(p_solve=p_solve)


def model_version(path) -> str:
    """The first 12 hex digits of the file's SHA-256: changes with the model."""
    return hashlib.sha256(path.read_bytes()).hexdigest()[:12]


def build_server(
    servicer: CoachServicer, address: str
) -> tuple[grpc.Server, int, health.HealthServicer]:
    """A server with CoachService, health and reflection; not started yet."""
    server = grpc.server(futures.ThreadPoolExecutor(max_workers=8))
    coach_pb2_grpc.add_CoachServiceServicer_to_server(servicer, server)
    health_servicer = health.HealthServicer()
    health_pb2_grpc.add_HealthServicer_to_server(health_servicer, server)
    for name in ("", SERVICE):
        health_servicer.set(name, health_pb2.HealthCheckResponse.SERVING)
    names = (SERVICE, health.SERVICE_NAME, reflection.SERVICE_NAME)
    reflection.enable_server_reflection(names, server)
    port = server.add_insecure_port(address)
    return server, port, health_servicer


def main() -> None:
    logging.basicConfig(
        level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s: %(message)s"
    )
    start = time.perf_counter()
    problems = db.load_problems()
    first_seen = db.load_first_seen()
    score = Scorer(ARTIFACTS)
    version = model_version(ARTIFACTS / "model.onnx")
    pool = ConnectionPool(db.database_url(), min_size=1, max_size=8, open=True)
    pool.wait(timeout=5)
    log.info(
        "loaded %d problems, first_seen for %d, model %s in %.1f s",
        len(problems),
        len(first_seen),
        version,
        time.perf_counter() - start,
    )

    port = os.environ.get("ML_ADDR", "localhost:50051").rsplit(":", 1)[1]
    servicer = CoachServicer(pool, problems, first_seen, score, version)
    server, _, health_servicer = build_server(servicer, f"[::]:{port}")
    server.start()
    log.info("listening on :%s", port)

    def stop(signum, frame):
        log.info("got signal %d, stopping", signum)
        health_servicer.enter_graceful_shutdown()
        server.stop(grace=5)

    signal.signal(signal.SIGINT, stop)
    signal.signal(signal.SIGTERM, stop)
    server.wait_for_termination()
    pool.close()
    log.info("stopped")


if __name__ == "__main__":
    main()
