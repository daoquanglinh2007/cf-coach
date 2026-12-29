import json

import numpy as np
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


@pytest.mark.skipif(
    not (MODEL.exists() and META.exists()), reason="run export_onnx first"
)
def test_onnx_matches_pytorch_on_1000_rows():
    meta = json.loads(META.read_text())
    served, vocab = load_served(len(meta["columns"]))
    rng = np.random.default_rng(0)
    x = rng.normal(size=(1000, len(meta["columns"]))).astype(np.float32)
    tags = rng.integers(0, len(vocab) + 1, size=(1000, 5))
    tags[:10] = 0  # rows without tags
    with torch.no_grad():
        p_torch = served(torch.tensor(x), torch.tensor(tags)).numpy()
    assert np.abs(p_torch - onnx_proba(x, tags)).max() < 1e-4
