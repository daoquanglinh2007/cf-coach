import os

import grpc
import pytest
from grpc_health.v1 import health_pb2, health_pb2_grpc

from coach.v1 import coach_pb2, coach_pb2_grpc

pytestmark = pytest.mark.skipif(
    "DATABASE_URL" not in os.environ, reason="needs the database"
)


@pytest.fixture(scope="module")
def stub():
    from psycopg_pool import ConnectionPool

    from cfcoach_ml import db
    from cfcoach_ml.baselines import ARTIFACTS
    from cfcoach_ml.recommend import Scorer
    from cfcoach_ml.serve import CoachServicer, build_server

    pool = ConnectionPool(db.database_url(), min_size=1, max_size=2, open=True)
    servicer = CoachServicer(
        pool, db.load_problems(), db.load_first_seen(), Scorer(ARTIFACTS), "test"
    )
    server, port, _ = build_server(servicer, "localhost:0")  # 0: any free port
    server.start()
    channel = grpc.insecure_channel(f"localhost:{port}")
    yield channel
    channel.close()
    server.stop(grace=None)
    pool.close()


@pytest.fixture(scope="module")
def handle():
    from cfcoach_ml import db

    with db.connect() as conn:
        return conn.execute("SELECT handle FROM rating_history LIMIT 1").fetchone()[0]


def call(channel, method, request):
    return getattr(coach_pb2_grpc.CoachServiceStub(channel), method)(request, timeout=5)


def test_recommend_returns_count_items(stub, handle):
    resp = call(stub, "Recommend", coach_pb2.RecommendRequest(handle=handle, count=5))
    assert len(resp.items) == 5
    assert resp.model_version == "test"
    assert all(0 < item.p_solve < 1 and item.reason for item in resp.items)


def test_recommend_lowercases_the_handle(stub, handle):
    resp = call(stub, "Recommend", coach_pb2.RecommendRequest(handle=handle.upper()))
    assert len(resp.items) == 10  # count 0 means the default, 10


@pytest.mark.parametrize(
    "request_, code",
    [
        (
            coach_pb2.RecommendRequest(handle="bad handle!"),
            grpc.StatusCode.INVALID_ARGUMENT,
        ),
        (
            coach_pb2.RecommendRequest(handle="no_such_user_xyz"),
            grpc.StatusCode.NOT_FOUND,
        ),
        (
            coach_pb2.RecommendRequest(handle="x", count=-1),
            grpc.StatusCode.INVALID_ARGUMENT,
        ),
    ],
)
def test_recommend_errors(stub, request_, code):
    with pytest.raises(grpc.RpcError) as e:
        call(stub, "Recommend", request_)
    assert e.value.code() == code


def test_predict_solve_skips_unrated_and_unknown(stub, handle):
    from cfcoach_ml import db

    with db.connect() as conn:
        rated = conn.execute(
            "SELECT id FROM problems WHERE rating IS NOT NULL LIMIT 1"
        ).fetchone()[0]
        unrated = conn.execute(
            "SELECT id FROM problems WHERE rating IS NULL LIMIT 1"
        ).fetchone()[0]
    ids = [rated, unrated, "999999Z"]
    resp = call(
        stub,
        "PredictSolve",
        coach_pb2.PredictSolveRequest(handle=handle, problem_ids=ids),
    )
    assert list(resp.p_solve) == [rated]
    assert 0 < resp.p_solve[rated] < 1


def test_health_is_serving(stub):
    check = health_pb2_grpc.HealthStub(stub).Check
    resp = check(
        health_pb2.HealthCheckRequest(service="coach.v1.CoachService"), timeout=5
    )
    assert resp.status == health_pb2.HealthCheckResponse.SERVING
