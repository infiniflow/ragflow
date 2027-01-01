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
import logging

from .base import Base

logger = logging.getLogger(__name__)


class Session(Base):
    def __init__(self, rag, res_dict):
        self.id = None
        self.name = "New session"
        self.messages = [{"role": "assistant", "content": "Hi! I am your assistant, can I help you?"}]
        self.chat_id = None
        self.agent_id = None
        # Decide the type from the payload fields, not their order: a payload
        # carrying both ids used to route by whichever key came last, and a
        # payload carrying neither left the type unset so ask() raised
        # AttributeError instead of its "Unknown session type" error.
        self.__session_type = None
        if res_dict.get("agent_id") is not None:
            self.__session_type = "agent"
        elif res_dict.get("chat_id") is not None:
            self.__session_type = "chat"
        super().__init__(rag, res_dict)
        self._sync_history(res_dict)

    def _sync_history(self, res_dict):
        # Server payloads carry history as "message" (singular); keep the
        # public "messages" attribute in sync with it (and vice versa).
        if "messages" in res_dict and res_dict["messages"] is not None:
            history = res_dict["messages"]
        elif "message" in res_dict:
            history = res_dict["message"]
        else:
            history = self.messages
        if history is None:
            history = []
        self.messages = list(history) if isinstance(history, (list, tuple)) else history
        self.message = self.messages

    def ask(
        self,
        question="",
        stream=False,
        inputs=None,
        release=None,
        return_trace=None,
        **kwargs,
    ):
        """
        Ask a question to the session.

        Parameters
        ----------
        question : str
            The user's question. May be empty when the agent is driven solely by
            Begin component inputs.
        stream : bool
            If ``True``, yields ``Message`` objects as they arrive (SSE streaming).
            If ``False``, yields a single ``Message`` with the final answer.
        inputs : dict, optional
            Values for variables declared on the agent's **Begin** component. Each
            value must be a dict containing at least a ``"value"`` key, and may
            include ``"type"``. Example::

                session.ask(
                    "",
                    stream=False,
                    inputs={"key1": {"type": "line", "value": "hello"}},
                )

            Only meaningful for agent sessions; ignored for chat sessions.
        release : bool, optional
            If ``True``, run against the latest published agent version instead of
            the editable draft. Only meaningful for agent sessions.
        return_trace : bool, optional
            If ``True``, include execution trace information in the response.
            Only meaningful for agent sessions.
        **kwargs
            Additional fields forwarded verbatim to the completion endpoint
            (e.g. ``session_id``, ``files``, ``user_id``, ``custom_header``).
            See the HTTP API reference for the full list.

        Raises
        ------
        RuntimeError
            If the server cancels a streaming agent run. Any content already
            yielded is a partial answer.
        """
        if inputs is not None:
            kwargs["inputs"] = inputs
        if release is not None:
            kwargs["release"] = release
        if return_trace is not None:
            kwargs["return_trace"] = return_trace

        if inputs is not None or release is not None or return_trace is not None:
            logger.debug(
                "Session.ask explicit-params session_type=%s session_id=%s input_keys=%s release=%s return_trace=%s",
                self.__session_type,
                getattr(self, "id", None),
                list(inputs.keys()) if isinstance(inputs, dict) else None,
                release,
                return_trace,
            )

        effective_question = self._effective_question(question, kwargs)
        if self.__session_type == "agent":
            res = self._ask_agent(effective_question, stream, **kwargs)
            if not effective_question:
                effective_question = self._last_user_text(kwargs.get("messages"))
        elif self.__session_type == "chat":
            res = self._ask_chat(effective_question, stream, **kwargs)
        else:
            raise Exception(f"Unknown session type: {self.__session_type}")  # noqa: TRY002

        if stream:
            last_content = ""
            for message in self._stream_messages(res):
                last_content = self._accumulate_streamed_content(last_content, message, self.__session_type)
                yield message
            self._record_exchange(effective_question, last_content, kwargs)
            return

        try:
            json_data = res.json()
        except ValueError:
            raise Exception(f"Invalid response {res}")  # noqa: TRY002
        if json_data.get("code", 0) != 0:
            raise Exception(json_data.get("message", "Unknown API error"))  # noqa: TRY002
        answer = self._structure_answer(json_data["data"], include_agent_metadata=self.__session_type == "agent")
        self._record_exchange(effective_question, answer.content, kwargs)
        yield answer

    def _effective_question(self, question, kwargs):
        if self.__session_type == "agent" and "query" in kwargs:
            return kwargs["query"]
        if self.__session_type == "chat" and "question" in kwargs:
            return kwargs["question"]
        return question

    @staticmethod
    def _last_user_text(messages):
        """Mirror the agent endpoint's final user message fallback for local history."""
        if not isinstance(messages, (list, tuple)) or not messages:
            return ""
        last = messages[-1]
        if not isinstance(last, dict) or last.get("role") != "user":
            return ""
        content = last.get("content")
        if isinstance(content, str):
            return content
        if not isinstance(content, (list, tuple)):
            return ""
        texts = (part.get("text") for part in content if isinstance(part, dict) and part.get("type") == "text")
        return "\n".join(text for text in texts if isinstance(text, str) and text)

    @staticmethod
    def _accumulate_streamed_content(last_content, message, session_type):
        if not message.content:
            return last_content
        if session_type != "agent":
            return message.content
        if message.waiting_for_user:
            return last_content
        return last_content + message.content

    def _record_exchange(self, question, answer_content, kwargs=None):
        """Append one ask() exchange to the local history exactly once.

        The server history already contains the current user message, so
        merging it and also appending the local question would duplicate
        that message; only the local copy is appended here, and it is
        skipped when the history already ends with the same user message.
        Calls targeting a different ``session_id`` leave this session's
        history untouched.
        """
        if kwargs and "session_id" in kwargs and kwargs["session_id"] != self.id:
            return
        if not isinstance(self.messages, list):
            self.messages = []
        if question and self._last_user_text(self.messages) != question:
            self.messages.append({"role": "user", "content": question})
        if answer_content:
            self.messages.append({"role": "assistant", "content": answer_content})
        self.message = self.messages

    def _stream_messages(self, res):
        # SSE is UTF-8 by spec (HTML5 §9.2.1), but requests decodes with the
        # response encoding, which falls back to ISO-8859-1 when the
        # Content-Type omits a charset parameter. Decode the raw bytes here
        # instead: requests would also split an already-decoded stream on
        # Unicode line boundaries such as U+0085 inside a JSON string, which
        # cuts one event into fragments that fail to parse and are dropped.
        for raw_line in res.iter_lines(decode_unicode=False):
            if not raw_line:
                continue  # Skip empty lines
            line = raw_line.decode("utf-8", errors="replace").strip()
            if line.startswith("data:"):
                content = line[len("data:") :].strip()
                if content == "[DONE]":
                    break  # End of stream
            else:
                content = line

            try:
                json_data = json.loads(content)
            except json.JSONDecodeError:
                continue  # Skip lines that are not valid JSON
            if not isinstance(json_data, dict):
                continue  # Skip valid JSON that is not an event object

            if json_data.get("code", 0) != 0:
                raise Exception(json_data.get("message", "Unknown API error"))  # noqa: TRY002

            if self.__session_type == "agent":
                message = self._agent_stream_message(json_data)
                if message is not None:
                    yield message
                continue

            event = json_data.get("event")
            if event and event != "message":
                continue
            if json_data.get("data") is True:
                return
            yield self._structure_answer(json_data["data"])

    def _agent_stream_message(self, json_data):
        event = json_data.get("event")
        data = json_data.get("data")
        if event == "cancelled":
            reason = data.get("message") if isinstance(data, dict) else None
            raise RuntimeError(reason or "Agent run was cancelled.")
        if event == "waiting_for_user":
            # An interrupted workflow may end the stream without any text.
            if not isinstance(data, dict):
                return None
            message = Message(self.rag, {"id": json_data.get("message_id"), "content": data.get("tips", "")})
            message.waiting_for_user = data
            return message
        if event and event not in {"message", "message_end"}:
            return None

        message = self._structure_answer(json_data)
        if event == "message_end":
            message.content = ""
            if not message.reference:
                return None
        return message

    @staticmethod
    def _extract_waiting_payload(event, json_data):
        if event == "waiting_for_user" and isinstance(json_data.get("data"), dict):
            return json_data["data"]
        return None

    @staticmethod
    def _apply_waiting_payload(message, event, waiting_payload):
        if event == "waiting_for_user" and isinstance(waiting_payload, dict):
            # Surface the pause form like the streaming path does, so
            # non-streaming callers do not lose cpn_id/tips/inputs.
            message.waiting_for_user = waiting_payload

    def _structure_answer(self, json_data, *, include_agent_metadata=False):
        """Construct a Message object from streaming or non-streaming response payloads."""
        answer = ""
        event = None
        message_id = None
        waiting_payload = None
        if self.__session_type == "agent":
            event = json_data.get("event")
            message_id = json_data.get("message_id")
            waiting_payload = self._extract_waiting_payload(event, json_data)
            if isinstance(json_data.get("data"), dict):
                json_data = json_data["data"]
            answer = json_data.get("content", "")
            if not message_id:
                message_id = json_data.get("id") or json_data.get("message_id")
        elif self.__session_type == "chat":
            answer = json_data.get("answer", "")
            message_id = json_data.get("id")
        reference = json_data.get("reference", {})
        temp_dict = {"id": message_id, "content": answer, "role": "assistant"}
        if reference and "chunks" in reference:
            chunks = reference["chunks"]
            if isinstance(chunks, dict):
                chunks = list(chunks.values())
            temp_dict["reference"] = chunks
            if self.__session_type == "agent":
                reference_count = len(chunks) if isinstance(chunks, list) else 0
                logger.debug("Session.ask parsed agent references session_id=%s event=%s reference_count=%s", self.id, event, reference_count)
        if include_agent_metadata and "usage" in json_data:
            temp_dict["usage"] = json_data["usage"]
        message = Message(self.rag, temp_dict)
        self._apply_waiting_payload(message, event, waiting_payload)
        if include_agent_metadata and "structured" in json_data:
            # Component IDs and output keys are arbitrary JSON keys and can collide with Base attributes.
            message.structured = json_data["structured"]
        return message

    def _ask_chat(self, question: str, stream: bool, **kwargs):
        json_data = {"question": question, "stream": stream, "session_id": self.id}
        json_data.update(kwargs)
        res = self.post(f"/chats/{self.chat_id}/completions", json_data, stream=stream)
        return res

    def _ask_agent(self, question: str, stream: bool, **kwargs):
        json_data = {
            "agent_id": self.agent_id,
            "query": question,
            "stream": stream,
            "session_id": self.id,
            "openai-compatible": False,
        }
        json_data.update(kwargs)
        res = self.post("/agents/chat/completions", json_data, stream=stream)
        return res

    def update(self, update_message):
        if self.__session_type != "chat":
            raise Exception(f"Session.update is only supported for chat sessions, got session type: {self.__session_type}")  # noqa: TRY002
        res = self.patch(f"/chats/{self.chat_id}/sessions/{self.id}", update_message)
        res = res.json()
        if res.get("code") != 0:
            raise Exception(res.get("message"))  # noqa: TRY002
        # The service trims and truncates the name, so keep the persisted value
        # from the response instead of the one passed in.
        data = res.get("data")
        if isinstance(data, dict):
            self._update_from_dict(self.rag, data)
            if "messages" in data or "message" in data:
                self._sync_history(data)


class Message(Base):
    def __init__(self, rag, res_dict):
        self.content = "Hi! I am your assistant, can I help you?"
        self.reference = None
        self.role = "assistant"
        self.prompt = None
        self.waiting_for_user = None
        self.id = None
        super().__init__(rag, res_dict)
