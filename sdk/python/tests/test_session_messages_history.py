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
    assert session.messages == [{"role": "assistant", "content": "Hi, I'm your assistant, can I help you?"}]
    assert session.message == session.messages
