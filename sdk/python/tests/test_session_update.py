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


class MockRAG:
    def post(self, *args, **kwargs):
        pass


def _session_with_patch_response(payload):
    rag = MockRAG()
    rag.patch = MagicMock()
    rag.patch.return_value.json.return_value = payload
    return rag, Session(rag, {"id": "s", "chat_id": "c", "name": "original"})


def test_update_applies_the_persisted_name():
    """The service trims and truncates names, so its response is the source of truth."""
    rag, session = _session_with_patch_response({"code": 0, "data": {"id": "s", "name": "renamed"}})

    session.update({"name": "  renamed  "})

    assert session.name == "renamed"
    rag.patch.assert_called_once_with("/chats/c/sessions/s", {"name": "  renamed  "})


def test_update_returns_none():
    _, session = _session_with_patch_response({"code": 0, "data": {"id": "s", "name": "renamed"}})

    assert session.update({"name": "renamed"}) is None


def test_update_raises_and_keeps_the_old_name_when_the_service_fails():
    _, session = _session_with_patch_response({"code": 102, "message": "boom"})

    with pytest.raises(Exception, match="boom"):
        session.update({"name": "renamed"})

    assert session.name == "original"


def test_update_without_a_payload_leaves_the_session_unchanged():
    _, session = _session_with_patch_response({"code": 0})

    session.update({"name": "renamed"})

    assert session.name == "original"


@pytest.mark.parametrize("field", ["messages", "message"])
@pytest.mark.parametrize("history", [[], [{"role": "assistant", "content": "Latest answer"}]])
def test_update_syncs_history_aliases(field, history):
    _, session = _session_with_patch_response({"code": 0, "data": {"id": "s", "name": "renamed", field: history}})

    session.update({"name": "renamed"})

    assert session.messages == history
    assert session.message is session.messages


def test_update_without_history_keeps_history():
    _, session = _session_with_patch_response({"code": 0, "data": {"id": "s", "name": "renamed"}})
    previous = session.messages

    session.update({"name": "renamed"})

    assert session.messages is previous
    assert session.message is session.messages
