"""Session type detection must fail with the intended errors, not AttributeError."""

import pytest

from ragflow_sdk import RAGFlow, Session


def _session(payload):
    return Session(RAGFlow("token", "http://unit.invalid"), payload)


@pytest.mark.p2
@pytest.mark.parametrize("payload", [{"id": "session-1"}, {"id": "session-1", "chat_id": None, "agent_id": None}])
def test_ask_without_chat_or_agent_id_raises_unknown_session_type(payload):
    with pytest.raises(Exception, match="Unknown session type"):
        list(_session(payload).ask("hello", stream=False))


@pytest.mark.p2
@pytest.mark.parametrize("payload", [{"id": "session-1", "agent_id": "agent-1"}, {"id": "session-1"}, {"id": "session-1", "chat_id": None}])
def test_update_rejects_non_chat_sessions_without_request(payload, monkeypatch):
    session = _session(payload)
    monkeypatch.setattr(session, "patch", lambda *_args, **_kwargs: pytest.fail("no request should be sent"))
    with pytest.raises(Exception, match="only supported for chat sessions"):
        session.update({"name": "renamed"})
