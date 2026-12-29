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

import requests

from .base import Base

logger = logging.getLogger(__name__)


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
            raise Exception(f"Unknown session type: {self.__session_type}")  # noqa: TRY002

        if stream:
            if res.status_code >= 400:
                with res:
                    # Keep the API error message when the server returns JSON instead of SSE.
                    if res.headers.get("Content-Type", "").partition(";")[0].strip().lower() == "application/json":
                        try:
                            error = res.json()
                        except (ValueError, requests.RequestException):
                            error = None
                        if isinstance(error, dict) and error.get("code", 0) != 0 and error.get("message"):
                            raise requests.HTTPError(error["message"], response=res)
                    res.raise_for_status()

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

                if json_data.get("code", 0) != 0:
                    raise Exception(json_data.get("message", "Unknown API error"))  # noqa: TRY002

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
                    yield self._structure_answer(json_data["data"])
        else:
            try:
                json_data = res.json()
            except ValueError:
                raise Exception(f"Invalid response {res}")  # noqa: TRY002
            if json_data.get("code", 0) != 0:
                raise Exception(json_data.get("message", "Unknown API error"))  # noqa: TRY002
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
        res = self.patch(f"/chats/{self.chat_id}/sessions/{self.id}", update_message)
        res = res.json()
        if res.get("code") != 0:
            raise Exception(res.get("message"))  # noqa: TRY002


class Message(Base):
    def __init__(self, rag, res_dict):
        self.content = "Hi! I am your assistant, can I help you?"
        self.reference = None
        self.role = "assistant"
        self.prompt = None
        self.waiting_for_user = None
        self.id = None
        super().__init__(rag, res_dict)
