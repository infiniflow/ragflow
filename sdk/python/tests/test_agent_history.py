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

from ragflow_sdk import Agent, Chat


def test_list_agent_sessions_exposes_history_and_empty_turns():
    rag = MagicMock()
    turns = [{"role": "user", "content": "hello"}, {"role": "assistant", "content": "hi"}]
    rag.get.return_value.json.return_value = {
        "code": 0,
        "data": [{"agent_id": "a", "message": turns}, {"agent_id": "a", "message": []}],
    }
    first, empty = Agent(rag, {"id": "a"}).list_sessions()

    assert first.messages == turns
    assert first.message == turns
    assert empty.messages == []


def test_chat_history_uses_plural_field():
    rag = MagicMock()
    turns = [{"role": "user", "content": "hello"}]
    rag.get.return_value.json.return_value = {"code": 0, "data": [{"chat_id": "c", "messages": turns}]}

    assert Chat(rag, {"id": "c"}).list_sessions()[0].messages == turns


def test_metadata_only_session_has_no_transcript_or_synthetic_greeting():
    rag = MagicMock()
    row = {"id": "s", "name": "Restricted", "source": "agent"}
    rag.get.return_value.json.return_value = {"code": 0, "data": [row]}

    (session,) = Agent(rag, {"id": "a"}).list_sessions()

    assert session.id == "s"
    assert session.messages is None
    assert "messages" not in row
