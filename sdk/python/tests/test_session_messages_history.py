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
from ragflow_sdk.modules.session import Session

HISTORY = [
    {"role": "assistant", "content": "Hello!"},
    {"role": "user", "content": "Hi"},
    {"role": "assistant", "content": "How can I help?"},
]


def make_session(payload):
    return Session(MagicMock(), {"id": "session-1", **payload})


def test_server_message_history_populates_messages():
    session = make_session({"message": HISTORY})
    assert session.messages == HISTORY
    assert session.message == HISTORY


def test_messages_history_populates_message():
    session = make_session({"messages": HISTORY})
    assert session.messages == HISTORY
    assert session.message == HISTORY


def test_empty_server_message_clears_greeting():
    session = make_session({"message": []})
    assert session.messages == []
    assert session.message == []


def test_empty_messages_clears_greeting():
    session = make_session({"messages": [], "message": HISTORY})
    assert session.messages == []
    assert session.message == []


def test_no_history_keeps_greeting_in_both_fields():
    session = make_session({})
    assert session.messages == [
        {"role": "assistant", "content": "Hi! I am your assistant, can I help you?"},
    ]
    assert session.message == session.messages


def make_chat_session(history):
    rag = MagicMock()
    rag.post.return_value.json.return_value = {
        "code": 0,
        "data": {"id": "m1", "answer": "Answer", "reference": {}},
    }
    return Session(rag, {"id": "session-1", "chat_id": "chat-1", "message": history})


def test_ask_records_user_message_exactly_once():
    session = make_chat_session(list(HISTORY))
    answers = list(session.ask("New question", stream=False))
    assert [a.content for a in answers] == ["Answer"]
    assert session.messages == [
        *HISTORY,
        {"role": "user", "content": "New question"},
        {"role": "assistant", "content": "Answer"},
    ]
    assert session.message == session.messages


def test_ask_does_not_duplicate_user_message_already_in_history():
    history = [*HISTORY, {"role": "user", "content": "New question"}]
    session = make_chat_session(history)
    list(session.ask("New question", stream=False))
    assert [m for m in session.messages if m == {"role": "user", "content": "New question"}] == [{"role": "user", "content": "New question"}]
    assert session.messages[-1] == {"role": "assistant", "content": "Answer"}


def test_ask_accumulates_agent_deltas_into_history():
    rag = MagicMock()
    rag.post.return_value.status_code = 200
    rag.post.return_value.iter_lines.return_value = [
        b'data:{"event":"message","data":{"content":"Hello ","reference":[]}}',
        b'data:{"event":"message","data":{"content":"world","reference":[]}}',
        # waiting_for_user tips are yielded but must not be appended to history.
        b'data:{"event":"waiting_for_user","data":{"tips":"tip"}}',
        b'data:{"event":"message_end","data":{"content":"","reference":[]}}',
    ]
    session = Session(rag, {"id": "session-1", "agent_id": "agent-1", "messages": []})
    streamed = list(session.ask("q", stream=True))
    assert [message.content for message in streamed] == ["Hello ", "world", "tip"]
    assert streamed[-1].waiting_for_user == {"tips": "tip"}
    assert session.messages == [
        {"role": "user", "content": "q"},
        {"role": "assistant", "content": "Hello world"},
    ]
    assert session.message == session.messages


def test_ask_records_effective_agent_query_override():
    rag = MagicMock()
    rag.post.return_value.json.return_value = {
        "code": 0,
        "data": {"id": "m1", "content": "Reply", "reference": {}},
    }
    session = Session(rag, {"id": "session-1", "agent_id": "agent-1", "messages": []})
    list(session.ask("original", query="actual", messages=[{"role": "user", "content": "ignored"}], stream=False))
    assert session.messages == [
        {"role": "user", "content": "actual"},
        {"role": "assistant", "content": "Reply"},
    ]

    rag_stream = MagicMock()
    rag_stream.post.return_value.status_code = 200
    rag_stream.post.return_value.iter_lines.return_value = [
        b'data:{"event":"message","data":{"content":"Streamed","reference":[]}}',
        b'data:{"event":"message_end","data":{"content":"","reference":[]}}',
    ]
    stream_session = Session(
        rag_stream,
        {"id": "session-1", "agent_id": "agent-1", "messages": []},
    )
    list(stream_session.ask(query="only-kwarg", stream=True))
    assert stream_session.messages == [
        {"role": "user", "content": "only-kwarg"},
        {"role": "assistant", "content": "Streamed"},
    ]


@pytest.mark.parametrize(
    "stream, content, expected",
    [
        (False, "From messages", "From messages"),
        (True, [{"type": "text", "text": "First"}, {"type": "image_url"}, {"type": "text", "text": ""}, {"type": "text", "text": "Second"}], "First\nSecond"),
        (False, [{"type": "image_url"}], ""),
    ],
)
def test_ask_records_final_agent_message_when_query_is_empty(stream, content, expected):
    rag = MagicMock()
    rag.post.return_value.json.return_value = {"code": 0, "data": {"content": "Reply"}}
    rag.post.return_value.iter_lines.return_value = [b'data:{"event":"message","data":{"content":"Reply"}}', b"data:[DONE]"]
    session = Session(rag, {"id": "session-1", "agent_id": "agent-1", "message": HISTORY})
    messages = [*HISTORY, {"role": "user", "content": content}]

    list(session.ask(messages=messages, stream=stream))

    payload = rag.post.call_args.args[1]
    assert payload["query"] == ""
    assert payload["messages"] == messages
    turn = [{"role": "user", "content": expected}] if expected else []
    assert session.messages == [*HISTORY, *turn, {"role": "assistant", "content": "Reply"}]
    assert session.message is session.messages


def test_ask_does_not_duplicate_a_multipart_user_message_in_history():
    rag = MagicMock()
    rag.post.return_value.json.return_value = {"code": 0, "data": {"content": "Reply"}}
    message = {"role": "user", "content": [{"type": "text", "text": "Hi again"}]}
    history = [*HISTORY, {**message, "id": "server-id"}]
    session = Session(rag, {"id": "session-1", "agent_id": "agent-1", "messages": history})

    list(session.ask(messages=[message]))

    assert session.messages == [*history, {"role": "assistant", "content": "Reply"}]


def test_ask_skips_history_for_foreign_session_id():
    session = make_chat_session(list(HISTORY))
    list(session.ask("Foreign question", session_id="other-session", stream=False))
    assert session.messages == HISTORY
    assert session.message == HISTORY

    rag_stream = MagicMock()
    rag_stream.post.return_value.status_code = 200
    rag_stream.post.return_value.iter_lines.return_value = [
        b'data:{"event":"message","data":{"content":"Foreign reply","reference":[]}}',
        b'data:{"event":"message_end","data":{"content":"","reference":[]}}',
    ]
    agent_session = Session(
        rag_stream,
        {"id": "session-1", "agent_id": "agent-1", "messages": list(HISTORY)},
    )
    list(agent_session.ask("Foreign stream", session_id="other-session", stream=True))
    assert agent_session.messages == HISTORY
    assert agent_session.message == HISTORY

    list(session.ask("Own session question", session_id="session-1", stream=False))
    assert session.messages == [
        *HISTORY,
        {"role": "user", "content": "Own session question"},
        {"role": "assistant", "content": "Answer"},
    ]
