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
from ragflow_sdk import RAGFlow
from ragflow_sdk.modules.agent import Agent
from ragflow_sdk.modules.chat import Chat
from ragflow_sdk.modules.dataset import DataSet
from ragflow_sdk.modules.document import Document
from ragflow_sdk.modules.memory import Memory


def _mock_json_response(payload: dict) -> MagicMock:
    resp = MagicMock()
    resp.json.return_value = payload
    return resp


def test_list_datasets_handles_null_data():
    rag = RAGFlow("key", "http://localhost")
    rag.get = MagicMock(return_value=_mock_json_response({"code": 0, "data": None}))

    assert rag.list_datasets() == []


@pytest.mark.parametrize("data", [None, {"chats": None}])
def test_list_chats_handles_null_payload(data):
    rag = RAGFlow("key", "http://localhost")
    rag.get = MagicMock(return_value=_mock_json_response({"code": 0, "data": data}))

    assert rag.list_chats() == []


@pytest.mark.parametrize("data", [None, {"chunks": None}])
def test_retrieve_handles_null_chunks(data):
    rag = RAGFlow("key", "http://localhost")
    rag.post = MagicMock(return_value=_mock_json_response({"code": 0, "data": data}))

    assert rag.retrieve(dataset_ids=["ds1"], question="hello") == []


def test_list_agents_handles_null_canvas():
    rag = RAGFlow("key", "http://localhost")
    rag.get = MagicMock(return_value=_mock_json_response({"code": 0, "data": {"canvas": None}}))

    assert rag.list_agents() == []


@pytest.mark.parametrize("data", [None, {"memory_list": None, "total_count": 0}, {"memory_list": None, "total_count": None}])
def test_list_memory_handles_null_payload(data):
    rag = RAGFlow("key", "http://localhost")
    rag.get = MagicMock(return_value=_mock_json_response({"code": 0, "data": data}))

    res = rag.list_memory()
    assert res["memory_list"] == []
    assert res["total_count"] == 0


@pytest.mark.parametrize("data", [None, {"docs": None}])
def test_dataset_list_documents_handles_null_docs(data):
    rag = RAGFlow("key", "http://localhost")
    rag.get = MagicMock(return_value=_mock_json_response({"code": 0, "data": data}))
    ds = DataSet(rag, {"id": "ds1", "name": "test"})

    assert ds.list_documents() == []


def test_dataset_upload_documents_handles_null_data():
    rag = RAGFlow("key", "http://localhost")
    rag.post = MagicMock(return_value=_mock_json_response({"code": 0, "data": None}))
    ds = DataSet(rag, {"id": "ds1", "name": "test"})

    assert ds.upload_documents([{"display_name": "a.txt", "blob": b"hi"}]) == []


@pytest.mark.parametrize("data", [None, {"chunks": None}])
def test_document_list_chunks_handles_null_chunks(data):
    rag = RAGFlow("key", "http://localhost")
    rag.get = MagicMock(return_value=_mock_json_response({"code": 0, "data": data}))
    doc = Document(rag, {"id": "doc1", "dataset_id": "ds1"})

    assert doc.list_chunks() == []


def test_chat_and_agent_list_sessions_handle_null_data():
    rag = RAGFlow("key", "http://localhost")
    rag.get = MagicMock(return_value=_mock_json_response({"code": 0, "data": None}))

    assert Chat(rag, {"id": "chat1"}).list_sessions() == []
    assert Agent(rag, {"id": "agent1"}).list_sessions() == []


def test_updates_and_memory_config_handle_null_data():
    rag = RAGFlow("key", "http://localhost")
    null_resp = _mock_json_response({"code": 0, "data": None})
    rag.put = MagicMock(return_value=null_resp)
    rag.patch = MagicMock(return_value=null_resp)
    rag.get = MagicMock(return_value=null_resp)

    ds = DataSet(rag, {"id": "ds1", "name": "test", "pipeline_id": "pipe-1"})
    assert ds.parse_type == 2
    assert ds.update({"name": "renamed"}) is ds
    assert ds.pipeline_id == "pipe-1"
    assert ds.parse_type == 2

    doc = Document(rag, {"id": "doc1", "dataset_id": "ds1"})
    assert doc.update({"name": "renamed.txt"}) is doc

    mem = Memory(rag, {"id": "mem1", "name": "mem"})
    assert mem.update({"name": "mem2"}) is mem
    assert mem.get_config() is mem


def test_iter_documents_preserves_known_total_when_page_total_is_null():
    rag = RAGFlow("key", "http://localhost")
    rag.get = MagicMock(
        side_effect=[
            _mock_json_response({"code": 0, "data": {"docs": [{"id": "d1"}], "total": 3}}),
            _mock_json_response({"code": 0, "data": {"docs": [{"id": "d2"}], "total": None}}),
            _mock_json_response({"code": 0, "data": {"docs": [{"id": "d3"}], "total": 3}}),
        ]
    )
    ds = DataSet(rag, {"id": "ds1", "name": "test"})

    docs = list(ds.iter_documents(page_size=1))
    assert [doc.id for doc in docs] == ["d1", "d2", "d3"]


def test_iter_documents_continues_while_pages_are_full_when_total_is_unknown():
    rag = RAGFlow("key", "http://localhost")
    rag.get = MagicMock(
        side_effect=[
            _mock_json_response({"code": 0, "data": {"docs": [{"id": "d1"}, {"id": "d2"}], "total": None}}),
            _mock_json_response({"code": 0, "data": {"docs": [{"id": "d3"}], "total": None}}),
        ]
    )
    ds = DataSet(rag, {"id": "ds1", "name": "test"})

    docs = list(ds.iter_documents(page_size=2))
    assert [doc.id for doc in docs] == ["d1", "d2", "d3"]
