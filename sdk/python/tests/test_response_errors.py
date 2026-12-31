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

import pytest
import requests
from ragflow_sdk import RAGFlow
from ragflow_sdk.ragflow import RAGFlowError


def _response(status, body):
    res = requests.Response()
    res.status_code = status
    res._content = body
    return res


@pytest.mark.parametrize(
    "status, body, message",
    [
        (502, b"<html>Bad Gateway</html>", "Invalid response from server \\(HTTP 502\\)"),
        (500, b"[]", "Invalid response from server \\(HTTP 500\\)"),
        (401, b'{"code": 401}', "Request failed \\(HTTP 401\\)"),
        (200, b'{"code": 102, "message": "boom"}', "boom"),
    ],
)
@pytest.mark.parametrize("method", ["list_datasets", "list_models"])
def test_api_failures_raise_ragflow_error(monkeypatch, method, status, body, message):
    client = RAGFlow("key", "http://localhost")
    monkeypatch.setattr(client, "get", lambda *args, **kwargs: _response(status, body))

    with pytest.raises(RAGFlowError, match=message):
        getattr(client, method)()
