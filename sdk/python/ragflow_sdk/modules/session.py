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


def _is_native_turn(kwargs) -> bool:
    """Match the server: a request is a native turn once any turn option has a non-zero value.

    Native turns reject legacy mode, while turn_view_version=0 or empty
    client_message_id and config_version still make an ordinary request.
    """
    return bool(kwargs.get("turn_view_version") or kwargs.get("client_message_id") or kwargs.get("config_version"))


def _merge_fallback_answer(previous: str, data: dict) -> str:
    """Add one ordinary streamed chunk to the cumulative answer.

    Ordinary chunks carry their own <think> markers, so joining them gives the
    same text a legacy stream sends. The final chunk carries the whole answer;
    when it leaves out the reasoning, the reasoning streamed so far is kept.
    """
    answer = data.get("answer") or ""
    if not data.get("final"):
        return previous + answer
    if not answer:
        return previous
    think_end = previous.rfind("</think>")
    if think_end >= 0 and "<think>" not in answer and "</think>" not in answer:
        return previous[: think_end + len("</think>")] + answer
    return answer


class Session(Base):
    def __init__(self, rag, res_dict):
        self.id = None
        self.name = "New session"
        self.messages = [{"role": "assistant", "content": "Hi! I am your assistant, can I help you?"}]
        for key, value in res_dict.items():
            if key == "chat_id" and value is not None:
                self.chat_id = None
                self.__session_type = "chat"
            if key == "agent_id" and value is not None:
                self.agent_id = None
                self.__session_type = "agent"
        super().__init__(rag, res_dict)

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

        Notes
        -----
        A streamed chat answer is cumulative: each ``Message.content`` holds the
        whole answer so far. When a chat request carries native turn options
        (``turn_view_version``, ``client_message_id`` or ``config_version``) but
        native turn views are off for the tenant, the server answers it as an
        ordinary chat, and the answer is still yielded cumulatively. A stream
        that the server does answer as a native turn is yielded as it arrives.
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

        if self.__session_type == "agent":
            res = self._ask_agent(question, stream, **kwargs)
        elif self.__session_type == "chat":
            res = self._ask_chat(question, stream, **kwargs)
        else:
            raise Exception(f"Unknown session type: {self.__session_type}")

        if stream:
            # A native turn request is only answered as one when its first frame
            # says so. Otherwise the server fell back to an ordinary stream of
            # pieces, which is made cumulative here.
            native_requested = self.__session_type == "chat" and _is_native_turn(kwargs)
            fallback = None
            answer_so_far = ""
            for line in res.iter_lines(decode_unicode=True):
                if not line:
                    continue  # Skip empty lines
                line = line.strip()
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

                if json_data.get("code", 0) != 0:
                    raise Exception(json_data.get("message", "Unknown API error"))

                event = json_data.get("event", None)
                if event:
                    if self.__session_type == "agent" and event not in {"message", "message_end", "waiting_for_user"}:
                        continue
                    if self.__session_type == "chat" and event != "message":
                        continue

                if self.__session_type == "chat" and json_data.get("data") is True:
                    return
                if self.__session_type == "agent":
                    if event == "waiting_for_user":
                        # An interrupted workflow may end the stream without any text.
                        request = json_data.get("data")
                        if isinstance(request, dict):
                            message = Message(self.rag, {"id": json_data.get("message_id"), "content": request.get("tips", "")})
                            message.waiting_for_user = request
                            yield message
                        continue
                    message = self._structure_answer(json_data)
                    if event == "message_end":
                        message.content = ""
                        if message.reference:
                            yield message
                        continue
                    yield message
                else:
                    data = json_data["data"]
                    if native_requested and isinstance(data, dict):
                        if fallback is None:
                            fallback = data.get("turn_view_version") != 1
                            if fallback:
                                logger.debug("Session.ask native turn answered as an ordinary stream session_id=%s", self.id)
                        if fallback:
                            answer_so_far = _merge_fallback_answer(answer_so_far, data)
                            data = {**data, "answer": answer_so_far}
                    yield self._structure_answer(data)
        else:
            try:
                json_data = res.json()
            except ValueError:
                raise Exception(f"Invalid response {res}")
            if json_data.get("code", 0) != 0:
                raise Exception(json_data.get("message", "Unknown API error"))
            yield self._structure_answer(json_data["data"])

    def _structure_answer(self, json_data):
        """Construct a Message object from streaming or non-streaming response payloads."""
        answer = ""
        event = None
        message_id = None
        if self.__session_type == "agent":
            event = json_data.get("event")
            message_id = json_data.get("message_id")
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
        message = Message(self.rag, temp_dict)
        return message

    def _ask_chat(self, question: str, stream: bool, **kwargs):
        json_data = {"question": question, "stream": stream, "chat_id": self.chat_id, "session_id": self.id}
        json_data.update(kwargs)
        if stream and not _is_native_turn(kwargs):
            # /chat/completions streams deltas by default. Legacy mode keeps each
            # chunk's answer cumulative, as Session.ask has always returned it.
            json_data.setdefault("legacy", True)
        res = self.post("/chat/completions", json_data, stream=stream)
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
        res = self.patch(f"/chats/{self.chat_id}/sessions/{self.id}", update_message)
        res = res.json()
        if res.get("code") != 0:
            raise Exception(res.get("message"))


class Message(Base):
    def __init__(self, rag, res_dict):
        self.content = "Hi! I am your assistant, can I help you?"
        self.reference = None
        self.role = "assistant"
        self.prompt = None
        self.waiting_for_user = None
        self.id = None
        super().__init__(rag, res_dict)
