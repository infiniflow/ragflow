#
#  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
#
#  Licensed under the Apache License, Version 2.0 (the "License");
#  you may not use this file except in compliance with the License.
#  You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#
#  Unless required by applicable law or agreed to in writing, software
#  distributed under the License is distributed on an "AS IS" BASIS,
#  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
#  See the License for the specific language governing permissions and
#  limitations under the License.
#
"""``get_scores`` must hand ``rerank_with_knn`` a cosine, not the raw kNN ``_score``.

Elasticsearch scores a hit on a ``similarity: cosine`` dense_vector as
(1 + cos) / 2, so an orthogonal chunk comes back as 0.5.
"""

import pytest

from common import settings  # noqa: F401  # resolves the es_conn_base <-> settings import cycle
from rag.utils import es_conn

pytestmark = pytest.mark.p2


def _connection():
    factory = es_conn.ESConnection
    cls = next(cell.cell_contents for cell in factory.__closure__ or () if isinstance(cell.cell_contents, type))
    return cls.__new__(cls)


def _res(*hits):
    return {"hits": {"hits": [{"_id": doc_id, "_score": score} for doc_id, score in hits]}}


def test_cosine_knn_scores_map_back_to_cosine():
    # _score values ES 8.11.3 returns for unit vectors at cosine 1.0, 0.6 and 0.0
    scores = _connection().get_scores(_res(("same", 1.0), ("near", 0.8), ("orthogonal", 0.5)))

    assert scores["same"] == pytest.approx(1.0)
    assert scores["near"] == pytest.approx(0.6)
    assert scores["orthogonal"] == pytest.approx(0.0)


def test_hit_below_the_similarity_floor_stays_zero():
    # A candidate under the kNN `similarity` floor only matches the id filter, which scores 0.
    scores = _connection().get_scores(_res(("below_floor", 0.0), ("no_score", None)))

    assert scores == {"below_floor": 0.0, "no_score": 0.0}
