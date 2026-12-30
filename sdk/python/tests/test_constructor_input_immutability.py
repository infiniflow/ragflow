#
#  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
#
#  Licensed under the Apache License, Version 2.0 (the "License");
#  you may not use this file except in compliance with the License.
#  You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#

"""SDK model constructors must not mutate the response dict they are given.

DataSet, Document, Chunk and Memory filter unknown response fields down to
the attributes they declare. That filtering used to pop the unknown keys out
of the caller's dict, so reusing the same response payload afterwards (for
logging, caching, or building a second object) silently lost those fields.
"""

import copy

import pytest

from ragflow_sdk.modules.chunk import Chunk
from ragflow_sdk.modules.dataset import DataSet
from ragflow_sdk.modules.document import Document
from ragflow_sdk.modules.memory import Memory


@pytest.mark.parametrize(
    ("model", "payload"),
    [
        (DataSet, {"id": "d1", "name": "ds", "future_field": {"x": 1}, "create_time": 123}),
        (Document, {"id": "doc1", "name": "a.pdf", "future_field": 1}),
        (Chunk, {"id": "c1", "content": "hi", "future_field": 1}),
        (Memory, {"id": "m1", "name": "mem", "future_field": 1}),
    ],
)
def test_constructor_does_not_mutate_input_dict(model, payload):
    original = copy.deepcopy(payload)

    obj = model(object(), payload)

    assert payload == original
    # Unknown fields are still filtered off the object itself.
    assert not hasattr(obj, "future_field")
    assert obj.id == original["id"]


def test_chunk_keeps_optional_fields_without_mutating_input():
    payload = {"id": "c1", "content": "hi", "compile_kwd": ["k"], "future_field": 1}
    original = copy.deepcopy(payload)

    chunk = Chunk(object(), payload)

    assert payload == original
    assert chunk.compile_kwd == ["k"]
