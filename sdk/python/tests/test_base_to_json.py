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
from unittest.mock import MagicMock

from ragflow_sdk.modules.agent import Agent
from ragflow_sdk.modules.base import Base
from ragflow_sdk.modules.dataset import DataSet
from ragflow_sdk.modules.document import Document
from ragflow_sdk.modules.session import Session


def test_to_json_omits_name_mangled_private_attributes():
    session = Session(
        rag=object(),
        res_dict={"id": "s1", "name": "chat", "chat_id": "c1", "_id": "mongo"},
    )
    payload = session.to_json()
    # Session.__session_type is internal state, stored name-mangled as
    # _Session__session_type; it must not leak into the serialized form.
    assert "_Session__session_type" not in payload
    assert payload["id"] == "s1"
    assert payload["name"] == "chat"
    # Single-underscore server fields are data, not private state.
    assert payload["_id"] == "mongo"


def test_to_json_omits_private_attributes_of_subclasses():
    class Widget(Base):
        def __init__(self, rag, res_dict):
            self.__token = "secret"
            super().__init__(rag, res_dict)

    widget = Widget(rag=object(), res_dict={"id": "w1", "nested": {"a": 1}})
    assert widget.to_json() == {"id": "w1", "nested": {"a": 1}}


def test_to_json_preserves_nested_rag_keys_while_omitting_root_client():
    client = object()
    dsl_payload = {
        "rag": {"top_k": 8, "rerank": True},
        "components": {
            "retrieval": {
                "rag": "hybrid",
                "params": {"rag": 0, "empty": {"rag": None}},
            }
        },
    }
    agent = Agent(rag=client, res_dict={"id": "agent-1", "dsl": dsl_payload})

    assert agent.rag is client
    serialized = agent.to_json()
    assert "rag" not in serialized
    assert serialized["dsl"] == dsl_payload
    assert json.loads(json.dumps(serialized))["dsl"] == dsl_payload


def test_top_level_rag_payload_key_preserves_sdk_client_and_serializes_payload():
    client = MagicMock()
    item = Base(rag=client, res_dict={"id": "b1", "rag": {"mode": "hybrid"}})

    assert item.rag is client
    item.post("/items", {"ok": True})
    client.post.assert_called_once_with("/items", {"ok": True}, stream=False, files=None)
    item.get("/items", {"page": 1})
    client.get.assert_called_once_with("/items", {"page": 1})
    item.rm("/items", {"ids": ["b1"]})
    client.delete.assert_called_once_with("/items", {"ids": ["b1"]})

    assert item.to_json() == {"id": "b1", "rag": {"mode": "hybrid"}}

    item._update_from_dict(client, {"rag": False})
    assert item.rag is client
    assert item.to_json() == {"id": "b1", "rag": False}
    assert json.loads(json.dumps(item.to_json())) == {"id": "b1", "rag": False}

    plain = Base(rag=client, res_dict={"id": "b2"})
    plain.rag = MagicMock()
    assert plain.to_json() == {"id": "b2"}


def test_non_callable_to_json_and_method_named_fields_do_not_break_serialization():
    client = MagicMock()
    payload = {
        "id": "cfg-1",
        "to_json": True,
        "post": "webhook",
        "get": {"timeout": 5, "to_json": "compact"},
        "nested": {"to_json": None, "put": 1, "patch": False, "rm": "soft"},
    }
    item = Base(rag=client, res_dict=payload)

    assert callable(item.to_json)
    serialized = item.to_json()
    assert serialized == payload
    assert json.loads(json.dumps(serialized)) == payload

    item.post("/check", {"id": "cfg-1"})
    client.post.assert_called_once_with("/check", {"id": "cfg-1"}, stream=False, files=None)


def test_to_json_recursively_serializes_base_instances_in_lists_and_dicts():
    client = object()
    cfg_one = DataSet.ParserConfig(client, {"chunk_token_size": 256, "rag": {"top_k": 4}})
    cfg_two = DataSet.ParserConfig(client, {"chunk_token_size": 512, "to_json": True})
    item = Base(
        rag=client,
        res_dict={
            "id": "container-1",
            "configs": [cfg_one, {"fallback": cfg_two, "nested_list": [Base(client, {"leaf": "ok"})]}],
        },
    )
    item.extra_map = {"primary": cfg_one, "pair": (cfg_two,)}

    serialized = item.to_json()
    assert serialized == {
        "id": "container-1",
        "configs": [
            {"chunk_token_size": 256, "rag": {"top_k": 4}},
            {"fallback": {"chunk_token_size": 512, "to_json": True}, "nested_list": [{"leaf": "ok"}]},
        ],
        "extra_map": {
            "primary": {"chunk_token_size": 256, "rag": {"top_k": 4}},
            "pair": ({"chunk_token_size": 512, "to_json": True},),
        },
    }
    round_tripped = json.loads(json.dumps(serialized))
    assert round_tripped["configs"][0] == {"chunk_token_size": 256, "rag": {"top_k": 4}}
    assert round_tripped["configs"][1]["fallback"] == {"chunk_token_size": 512, "to_json": True}
    assert round_tripped["extra_map"]["pair"] == [{"chunk_token_size": 512, "to_json": True}]


def test_subclass_compatibility_dataset_and_document_metadata():
    client = object()
    dataset = DataSet(
        rag=client,
        res_dict={
            "id": "ds-1",
            "name": "kb",
            "pipeline_id": "pipe-1",
            "parser_config": {"chunk_token_size": 128, "rag": {"enable": True}, "to_json": "v1"},
        },
    )
    ds_json = dataset.to_json()
    assert "rag" not in ds_json
    assert ds_json["parse_type"] == 2
    assert ds_json["parser_config"] == {"chunk_token_size": 128, "rag": {"enable": True}, "to_json": "v1"}
    assert json.loads(json.dumps(ds_json))["parser_config"] == {"chunk_token_size": 128, "rag": {"enable": True}, "to_json": "v1"}

    document = Document(
        rag=client,
        res_dict={
            "id": "doc-1",
            "dataset_id": "ds-1",
            "parser_config": {"pages": [[1, 10]], "rag": "auto", "to_json": False},
            "meta_fields": {"author": "Ada", "rag": "hybrid", "to_json": "exported"},
        },
    )
    assert document.meta_fields.to_json() == {"author": "Ada", "rag": "hybrid", "to_json": "exported"}
    doc_json = document.to_json()
    assert "rag" not in doc_json
    assert doc_json["meta_fields"] == {"author": "Ada", "rag": "hybrid", "to_json": "exported"}
    assert doc_json["parser_config"] == {"pages": [[1, 10]], "rag": "auto", "to_json": False}
    assert json.loads(json.dumps(doc_json))["meta_fields"] == {"author": "Ada", "rag": "hybrid", "to_json": "exported"}
