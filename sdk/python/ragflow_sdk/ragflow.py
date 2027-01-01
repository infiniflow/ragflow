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

from typing import Any

import requests

from .modules.agent import Agent
from .modules.chat import Chat
from .modules.chunk import Chunk
from .modules.dataset import DataSet
from .modules.memory import Memory


def _parse_response(res: Any) -> dict[str, Any]:
    """Decode an API response, so that failures surface as RAGFlowError."""
    status = getattr(res, "status_code", "unknown")
    try:
        body = res.json()
    except ValueError as e:
        raise RAGFlowError(f"Invalid response from server (HTTP {status})") from e
    if not isinstance(body, dict):
        raise RAGFlowError(f"Invalid response from server (HTTP {status})")
    if body.get("code") != 0 and not body.get("message"):
        body["message"] = f"Request failed (HTTP {status})"
    return body


class RAGFlowError(Exception):
    """An operation on the RAGFlow client failed."""


def _normalize_optional_id(value: Any, field: str) -> str | None:
    """Type-check and strip an optional mode-critical id."""
    if value is not None and not isinstance(value, str):
        raise ValueError(f"{field} must be a string")
    return value.strip() if value is not None else None


def _resolve_parser_selection(parse_type: Any, parser_id: str | None, pipeline_id: str | None, pipeline_version_id: str | None) -> dict[str, str]:
    """Validate the parser mode and return the corresponding dataset fields."""
    if isinstance(parse_type, bool) or not isinstance(parse_type, int) or parse_type not in (1, 2):
        raise ValueError("parse_type must be 1 (BuiltIn) or 2 (Pipeline)")

    if parse_type == 1:
        if pipeline_id:
            raise ValueError("pipeline_id must not be set when parse_type is 1 (BuiltIn)")
        if pipeline_version_id:
            raise ValueError("pipeline_version_id must be omitted when parse_type is 1 (BuiltIn)")
        if parser_id == "":
            raise ValueError("parser_id must not be empty when parse_type is 1 (BuiltIn)")
        return {"parser_id": parser_id or "general"}

    if parser_id:
        raise ValueError("parser_id must not be set when parse_type is 2 (Pipeline)")
    if not pipeline_id:
        raise ValueError("pipeline_id is required when parse_type is 2 (Pipeline)")
    if not pipeline_version_id:
        raise ValueError("pipeline_version_id is required when parse_type is 2 (Pipeline)")
    return {"pipeline_id": pipeline_id, "pipeline_version_id": pipeline_version_id}


class RAGFlow:
    def __init__(self, api_key, base_url, version="v1"):
        """
        api_url: http://<host_address>/api/v1
        """
        self.user_key = api_key
        self.api_url = f"{base_url}/api/{version}"
        self.authorization_header = {"Authorization": "{} {}".format("Bearer", self.user_key)}

    def post(self, path, json=None, stream=False, files=None):
        res = requests.post(url=self.api_url + path, json=json, headers=self.authorization_header, stream=stream, files=files)
        return res

    def get(self, path, params=None, json=None):
        res = requests.get(url=self.api_url + path, params=params, headers=self.authorization_header, json=json)
        return res

    def delete(self, path, json):
        res = requests.delete(url=self.api_url + path, json=json, headers=self.authorization_header)
        return res

    def put(self, path, json):
        res = requests.put(url=self.api_url + path, json=json, headers=self.authorization_header)
        return res

    def patch(self, path, json):
        res = requests.patch(url=self.api_url + path, json=json, headers=self.authorization_header)
        return res

    def list_models(self, model_type: str | None = None) -> list[dict[str, Any]]:
        """List active models on configured, active provider instances in the current tenant."""
        if model_type is not None:
            model_type = model_type.strip().lower()
            # The server treats an unknown type as an unfiltered query.
            if model_type not in ("chat", "embedding", "asr", "speech2text", "vlm", "vision", "image2text", "rerank", "tts", "ocr", "decision", "scoring"):
                raise ValueError(f"Unsupported model_type: {model_type!r}")

        res = _parse_response(self.get("/models", params={"type": model_type}))
        if res.get("code") != 0:
            raise RAGFlowError(res.get("message"))
        models = []
        for model in res["data"]:
            # The server also lists built-ins without a tenant-configured provider instance.
            if not (model.get("tenant_id") and model.get("provider_id") and model.get("instance_id")):
                continue
            if model.get("status") == "active" and model.get("instance_status") == "active":
                models.append(model)
        return models

    def create_dataset(
        self,
        name: str,
        parse_type: int = 1,
        parser_id: str | None = None,
        pipeline_id: str | None = None,
        embedding_model: str | None = None,
        permission: str = "me",
        parser_config: DataSet.ParserConfig | None = None,
        language: str | None = None,
        *,
        pipeline_version_id: str | None = None,
    ) -> DataSet:
        """Create a dataset with a builtin parser or an ingestion pipeline.

        ``parse_type=1`` selects a builtin parser and defaults ``parser_id`` to
        ``"general"``. ``parse_type=2`` selects an ingestion pipeline and requires
        ``pipeline_id`` and a pinned ``pipeline_version_id``.
        """
        parser_id = _normalize_optional_id(parser_id, "parser_id")
        pipeline_id = _normalize_optional_id(pipeline_id, "pipeline_id")
        pipeline_version_id = _normalize_optional_id(pipeline_version_id, "pipeline_version_id")
        selection = _resolve_parser_selection(parse_type, parser_id, pipeline_id, pipeline_version_id)

        payload: dict[str, Any] = {
            "name": name,
            "parse_type": parse_type,
            "permission": permission,
            **selection,
        }
        if embedding_model is not None:
            payload["embedding_model"] = embedding_model
        if parser_config is not None:
            payload["parser_config"] = parser_config.to_json()
        if language is not None:
            payload["language"] = language

        res = self.post("/datasets", payload)
        res = _parse_response(res)
        if res.get("code") == 0:
            return DataSet(self, res["data"])
        raise RAGFlowError(res["message"])

    def delete_datasets(self, ids: list[str] | None = None, delete_all: bool = False):
        res = self.delete("/datasets", {"ids": ids, "delete_all": delete_all})
        res = _parse_response(res)
        if res.get("code") != 0:
            raise RAGFlowError(res["message"])

    def get_dataset(self, name: str):
        if not name or name.isspace():
            raise ValueError("Dataset name must not be blank")
        _list = self.list_datasets(name=name)
        if len(_list) > 0:
            return _list[0]
        raise RAGFlowError(f"Dataset {name} not found")

    def list_datasets(
        self, page: int = 1, page_size: int = 30, orderby: str = "create_time", desc: bool = True, id: str | None = None, ids: list[str] | None = None, name: str | None = None
    ) -> list[DataSet]:
        if id and ids:
            raise ValueError("Cannot use both 'id' and 'ids' parameters at the same time.")

        res = self.get(
            "/datasets",
            {
                "page": page,
                "page_size": page_size,
                "orderby": orderby,
                "desc": desc,
                "id": id,
                "ids": ids,
                "name": name,
            },
        )
        res = _parse_response(res)
        result_list = []
        if res.get("code") == 0:
            for data in res.get("data") or []:
                result_list.append(DataSet(self, data))
            return result_list
        raise RAGFlowError(res["message"])

    def create_chat(
        self,
        name: str,
        icon: str = "",
        dataset_ids: list[str] | None = None,
        llm_id: str | None = None,
        llm_setting: dict | None = None,
        prompt_config: dict | None = None,
        **kwargs,
    ) -> Chat:
        payload = {"name": name, "icon": icon, "dataset_ids": dataset_ids or []}
        if llm_id is not None:
            payload["llm_id"] = llm_id
        if llm_setting is not None:
            payload["llm_setting"] = llm_setting
        if prompt_config is not None:
            payload["prompt_config"] = prompt_config
        payload.update(kwargs)
        res = self.post("/chats", payload)
        res = _parse_response(res)
        if res.get("code") == 0:
            return Chat(self, res["data"])
        raise RAGFlowError(res["message"])

    def delete_chats(self, ids: list[str] | None = None, delete_all: bool = False):
        res = self.delete("/chats", {"ids": ids, "delete_all": delete_all})
        res = _parse_response(res)
        if res.get("code") != 0:
            raise RAGFlowError(res["message"])

    def get_chat(self, chat_id: str) -> Chat:
        res = self.get(f"/chats/{chat_id}")
        res = _parse_response(res)
        if res.get("code") == 0:
            return Chat(self, res["data"])
        raise RAGFlowError(res["message"])

    def list_chats(
        self,
        page: int = 1,
        page_size: int = 30,
        orderby: str = "create_time",
        desc: bool = True,
        id: str | None = None,
        name: str | None = None,
        keywords: str | None = None,
        owner_ids: str | list[str] | None = None,
    ) -> list[Chat]:
        res = self.get(
            "/chats",
            {
                "page": page,
                "page_size": page_size,
                "orderby": orderby,
                "desc": desc,
                "id": id,
                "name": name,
                "keywords": keywords,
                "owner_ids": owner_ids,
            },
        )
        res = _parse_response(res)
        result_list = []
        if res.get("code") == 0:
            for data in (res.get("data") or {}).get("chats") or []:
                result_list.append(Chat(self, data))
            return result_list
        raise RAGFlowError(res["message"])

    def retrieve(
        self,
        dataset_ids,
        document_ids=None,
        question="",
        page=1,
        page_size=30,
        similarity_threshold=0.2,
        vector_similarity_weight=0.3,
        top_k=1024,
        rerank_id: str | None = None,
        keyword: bool = False,
        cross_languages: list[str] | None = None,
        metadata_condition: dict | None = None,
        highlight: bool | None = None,
    ):
        if document_ids is None:
            document_ids = []
        data_json = {
            "page": page,
            "page_size": page_size,
            "similarity_threshold": similarity_threshold,
            "vector_similarity_weight": vector_similarity_weight,
            "top_k": top_k,
            "rerank_id": rerank_id,
            "keyword": keyword,
            "question": question,
            "dataset_ids": dataset_ids,
            "document_ids": document_ids,
            "cross_languages": cross_languages,
            "metadata_condition": metadata_condition,
        }
        if highlight is not None:
            data_json["highlight"] = highlight
        res = self.post("/retrieval", json=data_json)
        res = _parse_response(res)
        if res.get("code") == 0:
            chunks = []
            for chunk_data in (res.get("data") or {}).get("chunks") or []:
                chunk = Chunk(self, chunk_data)
                chunks.append(chunk)
            return chunks
        raise RAGFlowError(res.get("message"))

    def list_agents(self, page: int = 1, page_size: int = 30, orderby: str = "update_time", desc: bool = True) -> list[Agent]:
        res = self.get(
            "/agents",
            {
                "page": page,
                "page_size": page_size,
                "orderby": orderby,
                "desc": desc,
            },
        )
        res = _parse_response(res)
        result_list = []
        if res.get("code") == 0:
            data = res.get("data") or {}
            data_list = data.get("canvas") or []
            for data in data_list:
                result_list.append(Agent(self, data))
            return result_list
        raise RAGFlowError(res["message"])

    def get_agent(self, agent_id: str) -> Agent:
        res = self.get(f"/agents/{agent_id}")
        res = _parse_response(res)
        if res.get("code") == 0:
            return Agent(self, res["data"])
        raise RAGFlowError(res["message"])

    def create_agent(
        self,
        title: str,
        dsl: dict,
        description: str | None = None,
        canvas_type: str | None = None,
    ) -> None:
        req = {"title": title, "dsl": dsl}

        if description is not None:
            req["description"] = description

        if canvas_type is not None:
            req["canvas_type"] = canvas_type

        res = self.post("/agents", req)
        res = _parse_response(res)

        if res.get("code") != 0:
            raise RAGFlowError(res["message"])

    def update_agent(
        self,
        agent_id: str,
        title: str | None = None,
        description: str | None = None,
        dsl: dict | None = None,
        canvas_type: str | None = None,
    ) -> None:
        req = {}

        if title is not None:
            req["title"] = title

        if description is not None:
            req["description"] = description

        if dsl is not None:
            req["dsl"] = dsl

        if canvas_type is not None:
            req["canvas_type"] = canvas_type

        res = self.put(f"/agents/{agent_id}", req)
        res = _parse_response(res)

        if res.get("code") != 0:
            raise RAGFlowError(res["message"])

    def delete_agent(self, agent_id: str) -> None:
        res = self.delete(f"/agents/{agent_id}", {})
        res = _parse_response(res)

        if res.get("code") != 0:
            raise RAGFlowError(res["message"])

    def create_memory(self, name: str, memory_type: list[str], embd_id: str, llm_id: str):
        payload = {"name": name, "memory_type": memory_type, "embd_id": embd_id, "llm_id": llm_id}
        res = self.post("/memories", payload)
        res = _parse_response(res)
        if res.get("code") != 0:
            raise RAGFlowError(res["message"])
        return Memory(self, res["data"])

    def list_memory(
        self,
        page: int = 1,
        page_size: int = 50,
        tenant_id: str | list[str] | None = None,
        memory_type: str | list[str] | None = None,
        storage_type: str | None = None,
        keywords: str | None = None,
    ) -> dict:
        res = self.get(
            "/memories",
            {
                "page": page,
                "page_size": page_size,
                "owner_ids": tenant_id,
                "memory_type": memory_type,
                "storage_type": storage_type,
                "keywords": keywords,
            },
        )
        res = _parse_response(res)
        if res.get("code") != 0:
            raise RAGFlowError(res["message"])
        data = res.get("data") or {}
        result_list = []
        for item in data.get("memory_list") or []:
            result_list.append(Memory(self, item))
        total_count = data.get("total_count")
        return {"code": res.get("code", 0), "message": res.get("message"), "memory_list": result_list, "total_count": 0 if total_count is None else total_count}

    def delete_memory(self, memory_id: str):
        res = self.delete(f"/memories/{memory_id}", {})
        res = _parse_response(res)
        if res.get("code") != 0:
            raise RAGFlowError(res["message"])

    def add_message(
        self,
        memory_id: list[str],
        agent_id: str,
        session_id: str,
        user_input: str,
        agent_response: str,
        user_id: str = "",
        *,
        conversation_at: str | None = None,
    ) -> str:
        """Append a conversation turn to one or more memories.

        For API key authentication, supply the external user's ``user_id``.
        When importing history, pass the original time as ``conversation_at``.
        """
        payload = {"memory_id": memory_id, "agent_id": agent_id, "session_id": session_id, "user_input": user_input, "agent_response": agent_response, "user_id": user_id}
        if conversation_at is not None:
            payload["conversation_at"] = conversation_at
        res = self.post("/messages", payload)
        res = _parse_response(res)
        if res.get("code") != 0:
            raise RAGFlowError(res["message"])
        return res["message"]

    def search_message(
        self,
        query: str,
        memory_id: list[str],
        agent_id: str | None = None,
        session_id: str | None = None,
        user_id: str | None = None,
        similarity_threshold: float = 0.2,
        keywords_similarity_weight: float = 0.7,
        top_n: int = 20,
        message_type: str | list[str] | None = None,
        offset: int | None = None,
        as_of: str | None = None,
        valid_at_from: str | None = None,
        valid_at_to: str | None = None,
        query_date: str | None = None,
        raw_agent_chars: int | None = None,
        overrides: dict[str, Any] | None = None,
    ) -> list[dict]:
        params = {
            "query": query,
            "memory_id": memory_id,
            "agent_id": agent_id,
            "session_id": session_id,
            "user_id": user_id,
            "similarity_threshold": similarity_threshold,
            "keywords_similarity_weight": keywords_similarity_weight,
            "top_n": top_n,
        }
        for key, value in {
            "message_type": message_type,
            "offset": offset,
            "as_of": as_of,
            "valid_at_from": valid_at_from,
            "valid_at_to": valid_at_to,
            "query_date": query_date,
            "raw_agent_chars": raw_agent_chars,
        }.items():
            if value is not None:
                params[key] = value
        if overrides is not None:
            for key, value in overrides.items():
                if value is not None:
                    params[f"overrides[{key}]"] = value
        res = self.get("/messages/search", params)
        res = _parse_response(res)
        if res.get("code") != 0:
            raise RAGFlowError(res["message"])
        return res["data"]

    def get_recent_messages(self, memory_id: list[str], agent_id: str | None = None, session_id: str | None = None, limit: int = 10) -> list[dict]:
        params = {"memory_id": memory_id, "agent_id": agent_id, "session_id": session_id, "limit": limit}
        res = self.get("/messages", params)
        res = _parse_response(res)
        if res.get("code") != 0:
            raise RAGFlowError(res["message"])
        return res["data"]
