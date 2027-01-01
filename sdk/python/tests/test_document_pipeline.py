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

from unittest.mock import Mock

import pytest
from ragflow_sdk.modules.dataset import DataSet
from ragflow_sdk.modules.document import Document


@pytest.mark.parametrize("read_documents", [DataSet.list_documents, DataSet.iter_documents])
def test_listed_document_keeps_its_own_pipeline_version(read_documents):
    rag = Mock()
    row = {"id": "doc", "dataset_id": "ds", "pipeline_id": "pipe", "pipeline_version_id": "v1"}
    rag.get.return_value.json.return_value = {"code": 0, "data": {"docs": [row], "total": 1}}
    dataset = DataSet(rag, {"id": "ds", "pipeline_id": "pipe", "pipeline_version_id": "v2"})

    [document] = read_documents(dataset)

    assert document.pipeline_id == "pipe"
    assert document.pipeline_version_id == "v1"
    assert document.to_json()["pipeline_version_id"] == "v1"


def test_upload_returns_the_pipeline_without_guessing_its_version():
    rag = Mock()
    rag.post.return_value.json.return_value = {"code": 0, "data": [{"id": "doc", "dataset_id": "ds", "pipeline_id": "pipe"}]}
    dataset = DataSet(rag, {"id": "ds", "pipeline_id": "pipe", "pipeline_version_id": "v2"})

    [document] = dataset.upload_documents([{"display_name": "file.txt", "blob": b"text"}])

    assert document.pipeline_id == "pipe"
    assert document.pipeline_version_id is None


@pytest.mark.parametrize("builtin_fields", [{"pipeline_id": ""}, {}])
def test_switching_back_to_builtin_clears_the_previous_pipeline_version(builtin_fields):
    rag = Mock()
    document = Document(rag, {"id": "doc", "dataset_id": "ds"})
    pinned = {"id": "doc", "dataset_id": "ds", "parser_id": "", "pipeline_id": "pipe", "pipeline_version_id": "v1"}
    rag.patch.return_value.json.return_value = {"code": 0, "data": pinned}
    document.update({"parse_type": 2, "pipeline_id": "pipe", "pipeline_version_id": "v1"})
    assert document.pipeline_id == "pipe"
    assert document.pipeline_version_id == "v1"

    builtin = {"id": "doc", "dataset_id": "ds", "parser_id": "general", **builtin_fields}
    rag.patch.return_value.json.return_value = {"code": 0, "data": builtin}
    document.update({"parse_type": 1, "parser_id": "general"})

    assert document.pipeline_id == builtin_fields.get("pipeline_id")
    assert document.pipeline_version_id is None
    assert document.to_json()["pipeline_version_id"] is None


def test_update_without_a_document_keeps_the_known_pipeline():
    rag = Mock()
    document = Document(rag, {"id": "doc", "dataset_id": "ds", "pipeline_id": "pipe", "pipeline_version_id": "v1"})
    rag.patch.return_value.json.return_value = {"code": 0, "data": None}

    document.update({"name": "renamed.txt"})

    assert document.pipeline_id == "pipe"
    assert document.pipeline_version_id == "v1"
