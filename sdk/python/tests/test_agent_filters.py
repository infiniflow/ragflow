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

from ragflow_sdk import RAGFlow


def test_list_agents_encodes_multi_value_filters():
    rag = RAGFlow("test", "http://localhost")
    rag.get = MagicMock()
    rag.get.return_value.json.return_value = {"code": 0, "data": {"canvas": [{"id": "a"}]}}
    agents = rag.list_agents(2, 5, "create_time", False, keywords="travel", owner_ids=["u1", "u2"], tags=["city", "rail"])

    rag.get.assert_called_once_with(
        "/agents",
        {"page": 2, "page_size": 5, "orderby": "create_time", "desc": False, "keywords": "travel", "owner_ids": "u1,u2", "tags": "city,rail"},
    )
    assert [agent.id for agent in agents] == ["a"]


def test_list_agents_omits_empty_filters():
    rag = RAGFlow("test", "http://localhost")
    rag.get = MagicMock()
    rag.get.return_value.json.return_value = {"code": 0, "data": {"canvas": []}}

    assert rag.list_agents(tags=[], owner_ids=[]) == []
    rag.get.assert_called_once_with("/agents", {"page": 1, "page_size": 30, "orderby": "update_time", "desc": True})
