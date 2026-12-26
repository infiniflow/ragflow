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

from ragflow_sdk import Session


def test_agent_stream_keeps_session_id_on_text_and_pause():
    rag = MagicMock()
    rag.post.return_value.iter_lines.return_value = [
        'data: {"event":"message","session_id":"run","message_id":"m","data":{"content":"Hi"}}',
        'data: {"event":"waiting_for_user","session_id":"run","data":{"cpn_id":"form"}}',
        "data: [DONE]",
    ]
    session = Session(rag, {"agent_id": "a", "id": "original"})
    text, pause = session.ask("start", stream=True, session_id="run")

    assert text.id == "m"
    assert text.session_id == pause.session_id == "run"
    assert session.id == "original"


def test_empty_agent_run_keeps_resume_id_in_both_modes():
    rag = MagicMock()
    session = Session(rag, {"agent_id": "a"})
    rag.post.return_value.json.return_value = {"code": 0, "data": {"session_id": "s1"}}
    rag.post.return_value.iter_lines.return_value = ['data: {"session_id":"s2","data":{}}', "data: [DONE]"]

    assert next(session.ask()).session_id == "s1"
    assert next(session.ask(stream=True)).session_id == "s2"
