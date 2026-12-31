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

import json
from unittest.mock import Mock, patch
from urllib.parse import parse_qs, urlsplit

import pytest
from beartype.roar import BeartypeCallHintParamViolation
from ragflow_sdk import Agent, DataSet, Memory, RAGFlow


def test_list_documents_sends_repeated_filters_and_one_json_condition():
    dataset = DataSet(RAGFlow("test", "http://ragflow.invalid"), {"id": "dataset"})
    condition = {"logic": "and", "conditions": [{"name": "team", "comparison_operator": "is", "value": "研发 & QA+1"}]}

    with patch("requests.Session.send") as send:
        send.return_value.json.return_value = {"code": 0, "data": {"docs": [{"id": "report"}]}}
        docs = dataset.list_documents(ids=["report", "notes"], suffix=["pdf", "txt"], run=["COMPLETED", "RUNNING"], metadata_condition=condition)

    assert [doc.id for doc in docs] == ["report"]
    query = parse_qs(urlsplit(send.call_args.args[0].url).query)
    assert query["ids"] == ["report", "notes"]
    assert query["suffix"] == ["pdf", "txt"]
    assert query["run"] == ["COMPLETED", "RUNNING"]
    assert len(query["metadata_condition"]) == 1
    assert json.loads(query["metadata_condition"][0]) == condition


def test_iter_documents_captures_filters_before_fetching_pages():
    rag = Mock()
    rag.get.return_value.json.side_effect = [
        {"code": 0, "data": {"docs": [{"id": "first"}], "total": 2}},
        {"code": 0, "data": {"docs": [{"id": "second"}], "total": 2}},
    ]
    suffixes = ["pdf"]
    statuses = ["COMPLETED"]
    condition = {"conditions": [{"name": "year", "comparison_operator": ">", "value": "2020"}]}
    docs = DataSet(rag, {"id": "dataset"}).iter_documents(page_size=1, suffix=suffixes, run=statuses, metadata_condition=condition)
    rag.get.assert_not_called()
    suffixes.clear()
    condition["conditions"][0]["value"] = "2025"
    assert next(docs).id == "first"
    statuses.append("FAILED")
    assert [doc.id for doc in docs] == ["second"]
    for page, request in enumerate(rag.get.call_args_list, start=1):
        params = request.args[1]
        assert params["page"] == page
        assert params["suffix"] == ["pdf"]
        assert params["run"] == ["COMPLETED"]
        assert json.loads(params["metadata_condition"])["conditions"][0]["value"] == "2020"


def test_list_documents_omits_unused_filters_and_accepts_single_values():
    rag = Mock()
    rag.get.return_value.json.return_value = {"code": 0, "data": {"docs": []}}
    dataset = DataSet(rag, {"id": "dataset"})
    dataset.list_documents(suffix=[], run=None, metadata_condition=None)
    assert {"suffix", "run", "metadata_condition"}.isdisjoint(rag.get.call_args.args[1])
    dataset.list_documents(suffix="pdf", run="FAILED")
    assert rag.get.call_args.args[1]["suffix"] == "pdf"
    assert rag.get.call_args.args[1]["run"] == "FAILED"


def test_agent_list_sessions_explicit_none_matches_omitted_filter():
    rag = Mock()
    rag.get.return_value.json.return_value = {"code": 0, "data": []}
    agent = Agent(rag, {"id": "agent-1"})

    assert agent.list_sessions() == []
    omitted = rag.get.call_args
    assert agent.list_sessions(id=None) == []
    assert rag.get.call_args == omitted
    assert agent.list_sessions(id="session-1") == []
    assert rag.get.call_args.args[1]["id"] == "session-1"

    with pytest.raises(BeartypeCallHintParamViolation):
        agent.list_sessions(id=1)
    assert rag.get.call_count == 3


@pytest.mark.parametrize("field, value", [("agent_id", "agent-1"), ("agent_id", ["agent-1", "agent-2"]), ("keywords", "sample")])
def test_memory_list_messages_explicit_none_matches_omitted_filter(field, value):
    rag = Mock()
    data = {"messages": {"message_list": [], "total_count": 0}, "storage_type": "table"}
    rag.get.return_value.json.return_value = {"code": 0, "data": data}
    memory = Memory(rag, {"id": "memory-1"})

    assert memory.list_memory_messages() == data
    omitted = rag.get.call_args
    assert memory.list_memory_messages(**{field: None}) == data
    assert rag.get.call_args == omitted
    assert memory.list_memory_messages(**{field: value}) == data
    assert rag.get.call_args.args[1][field] == value

    with pytest.raises(BeartypeCallHintParamViolation):
        memory.list_memory_messages(**{field: 1})
    assert rag.get.call_count == 3
