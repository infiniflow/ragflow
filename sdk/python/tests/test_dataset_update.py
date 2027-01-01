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

from ragflow_sdk.modules.dataset import DataSet


class FakeResponse:
    def __init__(self, payload):
        self._payload = payload

    def json(self):
        return self._payload


class FakeRAG:
    def __init__(self, data):
        self._data = data

    def put(self, path, json):
        return FakeResponse({"code": 0, "data": self._data})


def test_update_to_pipeline_clears_stale_parser_id():
    # The Go update handler always returns parser_id (datasetToMap sets it
    # unconditionally); after a BuiltIn -> Pipeline switch it clears the
    # stored value, so the response carries parser_id="" beside pipeline_id.
    dataset = DataSet(
        FakeRAG({"id": "d1", "parser_id": "", "pipeline_id": "p1", "pipeline_version_id": "v1"}),
        {"id": "d1", "parser_id": "general", "pipeline_id": None},
    )
    dataset.update({"parse_type": 2, "pipeline_id": "p1", "pipeline_version_id": "v1"})
    assert dataset.pipeline_id == "p1"
    assert dataset.parser_id == ""
    assert dataset.parse_type == 2
    assert dataset.to_json()["parser_id"] == ""


def test_update_to_builtin_clears_stale_pipeline_id():
    dataset = DataSet(FakeRAG({"id": "d1", "parser_id": "general"}), {"id": "d1", "parser_id": "", "pipeline_id": "p1"})
    dataset.update({"parse_type": 1, "parser_id": "general"})
    assert dataset.parser_id == "general"
    assert dataset.pipeline_id is None
    assert dataset.parse_type == 1


def test_update_keeps_parser_id_when_response_carries_it():
    dataset = DataSet(FakeRAG({"id": "d1", "parser_id": "book", "pipeline_id": None}), {"id": "d1", "parser_id": "general", "pipeline_id": None})
    dataset.update({"parse_type": 1, "parser_id": "book"})
    assert dataset.parser_id == "book"
