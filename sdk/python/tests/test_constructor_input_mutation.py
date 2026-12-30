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

import copy

import pytest
from ragflow_sdk.modules.chunk import Chunk
from ragflow_sdk.modules.dataset import DataSet
from ragflow_sdk.modules.document import Document
from ragflow_sdk.modules.memory import Memory


@pytest.mark.parametrize(
    ("model", "payload"),
    [
        (DataSet, {"id": "ds1", "name": "kb", "create_time": 123, "unknown_field_xyz": 1}),
        (Document, {"id": "doc1", "name": "a.pdf", "create_time": 456, "unknown_field_xyz": 1}),
        (Chunk, {"id": "c1", "content": "hello", "doc_type_kwd": "text", "unknown_field_xyz": 1}),
        (Memory, {"id": "m1", "name": "mem", "create_time": 101, "unknown_field_xyz": 1}),
    ],
)
def test_constructor_does_not_mutate_the_input_dict(model, payload):
    original = copy.deepcopy(payload)

    obj = model(rag=object(), res_dict=payload)

    # Unknown fields are filtered off the object, but the caller's dict
    # must keep them: it may be logged, cached, or reused afterwards.
    assert payload == original
    assert obj.id == original["id"]
    assert not hasattr(obj, "unknown_field_xyz")
