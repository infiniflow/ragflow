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
from beartype.roar import BeartypeCallHintParamViolation
from ragflow_sdk import RAGFlow


def _mock_json_response(payload: dict) -> MagicMock:
    resp = MagicMock()
    resp.json.return_value = payload
    return resp


@pytest.mark.parametrize("parse_type", [True, False])
def test_create_dataset_rejects_boolean_parse_type(parse_type):
    # `True == 1`, so a boolean would otherwise pass the BuiltIn check and be
    # serialized as JSON `true` where the API expects an integer parser mode.
    rag = RAGFlow("key", "http://localhost")
    rag.post = MagicMock()

    with pytest.raises(ValueError, match="parse_type must be"):
        rag.create_dataset(name="kb", parse_type=parse_type)

    rag.post.assert_not_called()


@pytest.mark.parametrize("parse_type", [0, 3])
def test_create_dataset_rejects_invalid_parse_type(parse_type):
    rag = RAGFlow("key", "http://localhost")
    rag.post = MagicMock()

    with pytest.raises(ValueError, match="parse_type must be"):
        rag.create_dataset(name="kb", parse_type=parse_type)

    rag.post.assert_not_called()


@pytest.mark.parametrize("parse_type", ["1", 1.5])
def test_create_dataset_rejects_mistyped_parse_type(parse_type):
    # The beartype import hook rejects non-int arguments before
    # create_dataset() runs.
    rag = RAGFlow("key", "http://localhost")
    rag.post = MagicMock()

    with pytest.raises(BeartypeCallHintParamViolation):
        rag.create_dataset(name="kb", parse_type=parse_type)

    rag.post.assert_not_called()


def test_create_dataset_sends_integer_parse_type():
    rag = RAGFlow("key", "http://localhost")
    rag.post = MagicMock(
        return_value=_mock_json_response({"code": 0, "data": {"id": "d1"}})
    )

    rag.create_dataset(name="kb", parse_type=1)

    payload = rag.post.call_args.args[1]
    assert payload["parse_type"] == 1
    # `type(...) is int` excludes bool, which is an int subclass.
    assert type(payload["parse_type"]) is int
