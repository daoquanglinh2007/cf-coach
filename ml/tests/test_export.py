import json

import numpy as np
import onnx
import pandas as pd
import pytest
import torch

from cfcoach_ml.baselines import make_prep
from cfcoach_ml.export_onnx import (
    META,
    MODEL,
    build_inputs,
    load_served,
    onnx_proba,
    prep_columns,
)
from cfcoach_ml.features import FEATURES


def test_build_inputs_matches_scikit_learn():
    rng = np.random.default_rng(0)
    df = pd.DataFrame(rng.exponential(5.0, size=(200, len(FEATURES))), columns=FEATURES)
    df = df.mask(rng.random(df.shape) < 0.1)  # 10% missing in every column
    prep = make_prep().fit(df.iloc[:150])
    expected = prep.transform(df.iloc[150:]).astype(np.float32)
    got = build_inputs(prep_columns(prep), df.iloc[150:])
    np.testing.assert_allclose(got, expected, rtol=0, atol=1e-6)


needs_model = pytest.mark.skipif(
    not (MODEL.exists() and META.exists()), reason="run export_onnx first"
)


def random_inputs(n_columns: int, n_vocab: int) -> tuple[np.ndarray, np.ndarray]:
    """1000 rows of x and tags; the first 10 rows have no tags."""
    rng = np.random.default_rng(0)
    x = rng.normal(size=(1000, n_columns)).astype(np.float32)
    tags = rng.integers(0, n_vocab + 1, size=(1000, 5))
    tags[:10] = 0
    return x, tags


@needs_model
def test_onnx_matches_pytorch_on_1000_rows():
    meta = json.loads(META.read_text())
    served, vocab = load_served(len(meta["columns"]))
    x, tags = random_inputs(len(meta["columns"]), len(vocab))
    with torch.no_grad():
        p_torch = served(torch.tensor(x), torch.tensor(tags)).numpy()
    assert np.abs(p_torch - onnx_proba(x, tags)).max() < 1e-4


@needs_model
def test_served_matches_the_trained_model():
    meta = json.loads(META.read_text())
    served, vocab = load_served(len(meta["columns"]))
    x, tags = map(torch.tensor, random_inputs(len(meta["columns"]), len(vocab)))
    with torch.no_grad():
        got = served(x, tags)
        expected = torch.sigmoid(served.model(x, tags) / served.temperature)
    assert (got - expected).abs().max() < 1e-6


@needs_model
def test_onnx_graph_has_no_loop():
    assert "Loop" not in {n.op_type for n in onnx.load(MODEL).graph.node}
