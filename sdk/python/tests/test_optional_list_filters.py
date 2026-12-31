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
from beartype.roar import BeartypeCallHintParamViolation
from ragflow_sdk import Agent, Memory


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
