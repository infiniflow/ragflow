#
#  Copyright 2025 The InfiniFlow Authors. All Rights Reserved.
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

from urllib.parse import parse_qs, urlsplit

import requests

from ragflow_sdk import RAGFlow


def test_search_message_type_query_parameters(monkeypatch):
    queries = []

    def capture(self, request, **kwargs):
        queries.append(parse_qs(urlsplit(request.url).query))
        response = requests.Response()
        response.status_code = 200
        response._content = b'{"code":0,"data":[]}'
        return response

    monkeypatch.setattr(requests.Session, "send", capture)
    rag = RAGFlow("test", "https://example.invalid")
    assert rag.search_message("plans", ["m"]) == []
    assert "message_type" not in queries[0]
    for kinds in ("raw", ["raw", "memory_facts"]):
        assert rag.search_message("plans", ["m", "n"], agent_id="a", message_type=kinds) == []
        assert queries[-1]["message_type"] == ([kinds] if isinstance(kinds, str) else kinds)
        assert queries[-1]["memory_id"] == ["m", "n"]
        assert queries[-1]["agent_id"] == ["a"]
