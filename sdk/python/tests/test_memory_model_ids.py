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

from unittest.mock import MagicMock

import pytest
from ragflow_sdk.modules.memory import Memory

MODEL_IDS = {
    "tenant_embd_id": "tenant-emb",
    "tenant_llm_id": "tenant-llm",
    "decision_id": "decision@Provider",
    "tenant_decision_id": "tenant-decision",
    "rerank_id": "rerank@Provider",
    "tenant_rerank_id": "tenant-rerank",
}


def _memory(rag=None, **extra):
    return Memory(rag, {"id": "mem1", "name": "mem", **extra})


def _mock_rag(data):
    rag = MagicMock()
    resp = MagicMock()
    resp.json.return_value = {"code": 0, "data": data}
    rag.put.return_value = resp
    rag.get.return_value = resp
    return rag


def test_memory_retains_model_ids_from_response():
    memory = _memory(**MODEL_IDS)

    for field, value in MODEL_IDS.items():
        assert getattr(memory, field) == value


def test_memory_model_ids_default_to_none_when_omitted():
    memory = _memory()

    for field in MODEL_IDS:
        assert getattr(memory, field) is None


@pytest.mark.parametrize("method", ["update", "get_config"])
def test_memory_refresh_clears_omitted_model_ids(method):
    # The server omits unset model bindings, so a response without them
    # means they were cleared and must not linger on the local object.
    memory = _memory(_mock_rag({"id": "mem1", "name": "mem"}), **MODEL_IDS)

    if method == "update":
        memory.update({"rerank_id": "", "decision_id": ""})
    else:
        memory.get_config()

    for field in MODEL_IDS:
        assert getattr(memory, field) is None


@pytest.mark.parametrize("data", [None, {}])
def test_memory_refresh_keeps_model_ids_on_empty_payload(data):
    memory = _memory(_mock_rag(data), **MODEL_IDS)

    memory.update({"name": "renamed"})

    for field, value in MODEL_IDS.items():
        assert getattr(memory, field) == value
