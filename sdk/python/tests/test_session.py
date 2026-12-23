#
#  Copyright 2025 The InfiniFlow Authors. All Rights Reserved.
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

from ragflow_sdk.modules.session import Session


class MockRAG:
    def post(self, *args, **kwargs):
        pass


def test_structure_answer_agent_non_streaming():
    """Verify non-streaming agent responses do not fail with KeyError: 'data'."""
    session = Session(MockRAG(), {"id": "sess_agent_1", "agent_id": "ag_1", "name": "Agent 1"})

    # Non-streaming Session.ask passes the already unwrapped json_data["data"] payload
    non_streaming_data = {"content": "This is a non-streaming agent answer.", "id": "msg_agent_123", "reference": {"chunks": [{"id": "chk_1", "content": "Knowledge reference 1"}]}}

    message = session._structure_answer(non_streaming_data)
    assert message.content == "This is a non-streaming agent answer."
    assert message.id == "msg_agent_123"
    assert message.role == "assistant"
    assert len(message.reference) == 1
    assert message.reference[0]["id"] == "chk_1"


def test_structure_answer_agent_streaming():
    """Verify streaming agent SSE messages unwrap the 'data' field properly."""
    session = Session(MockRAG(), {"id": "sess_agent_2", "agent_id": "ag_2", "name": "Agent 2"})

    # Streaming mode passes the outer SSE event dictionary
    streaming_event = {"event": "message", "message_id": "msg_sse_456", "data": {"content": "Streaming token delta", "reference": {"chunks": [{"id": "chk_2", "content": "Knowledge reference 2"}]}}}

    message = session._structure_answer(streaming_event)
    assert message.content == "Streaming token delta"
    assert message.id == "msg_sse_456"
    assert message.role == "assistant"
    assert len(message.reference) == 1


def test_structure_answer_agent_dict_chunks():
    """Verify agent responses with dictionary-encoded chunk mapping are normalized."""
    session = Session(MockRAG(), {"id": "sess_agent_chunks", "agent_id": "ag_chunks", "name": "Agent Chunks"})

    payload = {
        "content": "Answer with dict chunks",
        "message_id": "msg_chunk_dict",
        "data": {"content": "Answer with dict chunks", "reference": {"chunks": {"0": {"id": "chk_map_1", "content": "Map item 1"}, "1": {"id": "chk_map_2", "content": "Map item 2"}}}},
    }

    message = session._structure_answer(payload)
    assert message.content == "Answer with dict chunks"
    assert len(message.reference) == 2
    assert message.reference[0]["id"] == "chk_map_1"
    assert message.reference[1]["id"] == "chk_map_2"


def test_structure_answer_agent_fallback_id():
    """Verify fallback message ID resolution when message_id key is absent."""
    session = Session(MockRAG(), {"id": "sess_agent_id", "agent_id": "ag_id", "name": "Agent ID"})

    payload_with_id = {"content": "Fallback ID test", "id": "msg_fallback_id", "reference": {}}

    message = session._structure_answer(payload_with_id)
    assert message.content == "Fallback ID test"
    assert message.id == "msg_fallback_id"


def test_structure_answer_chat():
    """Verify chat sessions structure answer from 'answer' field."""
    session = Session(MockRAG(), {"id": "sess_chat_1", "chat_id": "chat_1", "name": "Chat 1"})

    chat_data = {"answer": "This is a direct chat answer.", "id": "msg_chat_789", "reference": {}}

    message = session._structure_answer(chat_data)
    assert message.content == "This is a direct chat answer."
    assert message.id == "msg_chat_789"
    assert message.role == "assistant"


def test_ask_agent_non_streaming_end_to_end():
    """Verify end-to-end Session.ask with stream=False on an agent session."""
    mock_rag = MockRAG()
    mock_response = MagicMock()
    mock_response.json.return_value = {
        "code": 0,
        "data": {
            "event": "message",
            "message_id": "msg_agent_end_to_end",
            "data": {
                "content": "Final workflow conclusion.",
                "reference": {"chunks": [{"id": "chk_3", "content": "Evidence doc"}]},
            },
        },
    }
    mock_rag.post = MagicMock(return_value=mock_response)

    session = Session(mock_rag, {"id": "sess_agent_3", "agent_id": "ag_3", "name": "Agent 3"})
    answers = list(session.ask("Analyze data", stream=False))

    assert len(answers) == 1
    assert answers[0].content == "Final workflow conclusion."
    assert answers[0].id == "msg_agent_end_to_end"
    assert len(answers[0].reference) == 1
    assert answers[0].reference[0]["id"] == "chk_3"


def test_ask_chat_posts_to_chat_completions_with_chat_id():
    """Verify chat sessions call POST /chat/completions and send chat_id in the body."""
    mock_rag = MockRAG()
    mock_response = MagicMock()
    mock_response.json.return_value = {"code": 0, "data": {"answer": "Chat answer.", "id": "msg_chat_end_to_end", "reference": {}}}
    mock_rag.post = MagicMock(return_value=mock_response)

    session = Session(mock_rag, {"id": "sess_chat_2", "chat_id": "chat_2", "name": "Chat 2"})
    answers = list(session.ask("Who are you?", stream=False))

    assert [answer.content for answer in answers] == ["Chat answer."]
    path, payload = mock_rag.post.call_args.args
    assert path == "/chat/completions"
    assert payload == {"question": "Who are you?", "stream": False, "chat_id": "chat_2", "session_id": "sess_chat_2"}


def test_ask_chat_streaming_requests_cumulative_answers():
    """Verify streaming chat asks /chat/completions for cumulative chunks, not deltas."""
    frames = [
        'data:{"code": 0, "data": {"id": "msg_1", "answer": "Hello"}}',
        'data:{"code": 0, "data": {"id": "msg_1", "answer": "Hello world"}}',
        'data:{"code": 0, "data": {"id": "msg_1", "answer": "Hello world", "final": true}}',
        'data:{"code": 0, "data": true}',
    ]
    mock_response = MagicMock()
    mock_response.iter_lines.return_value = frames
    mock_rag = MockRAG()
    mock_rag.post = MagicMock(return_value=mock_response)

    session = Session(mock_rag, {"id": "sess_chat_3", "chat_id": "chat_3", "name": "Chat 3"})
    answers = [answer.content for answer in session.ask("Who are you?", stream=True)]

    assert answers == ["Hello", "Hello world", "Hello world"]
    path, payload = mock_rag.post.call_args.args
    assert path == "/chat/completions"
    assert payload["legacy"] is True


def test_ask_chat_streaming_keeps_explicit_legacy_and_native_turns():
    """Verify an explicit legacy value and native turn requests are left as the caller sent them."""
    mock_response = MagicMock()
    mock_response.iter_lines.return_value = ['data:{"code": 0, "data": true}']
    mock_response.json.return_value = {"code": 0, "data": {"answer": "Hello", "id": "msg_4"}}
    mock_rag = MockRAG()
    mock_rag.post = MagicMock(return_value=mock_response)
    session = Session(mock_rag, {"id": "sess_chat_4", "chat_id": "chat_4", "name": "Chat 4"})

    list(session.ask("Hi", stream=True, legacy=False))
    assert mock_rag.post.call_args.args[1]["legacy"] is False

    list(session.ask("Hi", stream=True, turn_view_version=1, client_message_id="turn-1"))
    assert "legacy" not in mock_rag.post.call_args.args[1]

    # zero or empty turn options are ordinary requests on the server, so they still stream cumulatively
    list(session.ask("Hi", stream=True, turn_view_version=0, client_message_id="", config_version=""))
    assert mock_rag.post.call_args.args[1]["legacy"] is True

    list(session.ask("Hi", stream=False))
    assert "legacy" not in mock_rag.post.call_args.args[1]


def test_agent_stream_surfaces_input_request_after_text():
    rag = MockRAG()
    rag.post = MagicMock()
    rag.post.return_value.iter_lines.return_value = [
        'data: {"event":"node_started","data":{}}',
        'data: {"event":"message","data":{"content":"One step left."}}',
        'data: {"event":"waiting_for_user","message_id":"m1","data":{"cpn_id":"form","tips":"Pick a city","inputs":{"city":{"type":"line"}}}}',
        "data:[DONE]",
    ]
    session = Session(rag, {"id": "s", "agent_id": "a"})
    messages = list(session.ask("Start", stream=True))

    assert [msg.content for msg in messages] == ["One step left.", "Pick a city"]
    assert messages[0].waiting_for_user is None
    assert messages[1].id == "m1"
    assert messages[1].waiting_for_user == {"cpn_id": "form", "tips": "Pick a city", "inputs": {"city": {"type": "line"}}}


def test_agent_stream_surfaces_pause_without_tips():
    rag = MockRAG()
    rag.post = MagicMock()
    rag.post.return_value.iter_lines.return_value = [
        'data: {"event":"waiting_for_user","data":{"cpn_id":"form"}}',
        "data:[DONE]",
    ]
    session = Session(rag, {"id": "s", "agent_id": "a"})
    messages = list(session.ask("Start", stream=True))

    assert len(messages) == 1
    assert messages[0].content == ""
    assert messages[0].waiting_for_user == {"cpn_id": "form"}


def test_chat_stream_still_filters_agent_input_requests():
    rag = MockRAG()
    rag.post = MagicMock()
    rag.post.return_value.iter_lines.return_value = [
        'data: {"event":"waiting_for_user","data":{"cpn_id":"form"}}',
        'data: {"event":"message","data":{"answer":"Chat reply"}}',
        "data:[DONE]",
    ]
    session = Session(rag, {"id": "s", "chat_id": "chat"})
    messages = list(session.ask("Start", stream=True))

    assert [msg.content for msg in messages] == ["Chat reply"]


def _streaming_session(frames, chat_id):
    mock_response = MagicMock()
    mock_response.iter_lines.return_value = frames
    mock_rag = MockRAG()
    mock_rag.post = MagicMock(return_value=mock_response)
    return Session(mock_rag, {"id": f"sess_{chat_id}", "chat_id": chat_id, "name": chat_id})


def test_ask_chat_native_turn_fallback_stays_cumulative():
    """Verify a native turn request answered as an ordinary stream still yields cumulative answers."""
    frames = [
        'data:{"code": 0, "data": {"id": "msg_5", "answer": "<think>", "start_to_think": true}}',
        'data:{"code": 0, "data": {"id": "msg_5", "answer": "plan"}}',
        'data:{"code": 0, "data": {"id": "msg_5", "answer": "</think>", "end_to_think": true}}',
        'data:{"code": 0, "data": {"id": "msg_5", "answer": "Hello"}}',
        'data:{"code": 0, "data": {"id": "msg_5", "answer": " world"}}',
        'data:{"code": 0, "data": {"id": "msg_5", "answer": "Hello world [ID:0]", "final": true}}',
        'data:{"code": 0, "data": true}',
    ]
    session = _streaming_session(frames, "chat_5")

    answers = [answer.content for answer in session.ask("Hi", stream=True, turn_view_version=1, client_message_id="turn-5")]

    assert answers == [
        "<think>",
        "<think>plan",
        "<think>plan</think>",
        "<think>plan</think>Hello",
        "<think>plan</think>Hello world",
        "<think>plan</think>Hello world [ID:0]",
    ]
    assert "legacy" not in session.rag.post.call_args.args[1]


def test_ask_chat_native_turn_stream_is_not_merged():
    """Verify frames of a stream the server answers as a native turn are yielded as they arrive."""
    frames = [
        'data:{"code": 0, "data": {"id": "msg_6", "answer": "", "turn_view_version": 1, "seq": 1, "phase": "starting"}}',
        'data:{"code": 0, "data": {"id": "msg_6", "answer": "Hello", "seq": 2, "delta_kind": "answer"}}',
        'data:{"code": 0, "data": {"id": "msg_6", "answer": " world", "seq": 3, "delta_kind": "answer"}}',
        'data:{"code": 0, "data": true}',
    ]
    session = _streaming_session(frames, "chat_6")

    answers = [answer.content for answer in session.ask("Hi", stream=True, turn_view_version=1, client_message_id="turn-6")]

    assert answers == ["", "Hello", " world"]


def test_ask_chat_fallback_final_keeps_streamed_answer_when_empty():
    """Verify an empty final chunk in a fallback stream keeps the answer streamed so far."""
    frames = [
        'data:{"code": 0, "data": {"id": "msg_7", "answer": "Hello"}}',
        'data:{"code": 0, "data": {"id": "msg_7", "answer": "", "final": true}}',
        'data:{"code": 0, "data": true}',
    ]
    session = _streaming_session(frames, "chat_7")

    answers = [answer.content for answer in session.ask("Hi", stream=True, turn_view_version=1, client_message_id="turn-7")]

    assert answers == ["Hello", "Hello"]
