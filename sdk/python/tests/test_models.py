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

from unittest.mock import patch

import pytest
from ragflow_sdk import RAGFlow


@pytest.fixture
def client():
    return RAGFlow("unit-token", "http://sdk.invalid")


@patch("requests.Session.send")
def test_list_models_preserves_instances_and_types(send, client):
    models = [
        {"name": "example", "provider_name": "A", "instance_name": "primary", "model_type": ["chat", "vlm"]},
        {"name": "example", "provider_name": "A", "instance_name": "backup", "model_type": ["chat"]},
    ]
    send.return_value.json.return_value = {"code": 0, "data": models}

    assert client.list_models() == models
    send.assert_called_once()
    request = send.call_args.args[0]
    assert (request.method, request.url) == ("GET", "http://sdk.invalid/api/v1/models")
    assert request.headers["Authorization"] == "Bearer unit-token"


@pytest.mark.parametrize(("model_type", "query_type"), [("chat", "chat"), (" Rerank ", "rerank"), ("vision", "vision")])
@patch("requests.Session.send")
def test_list_models_filters_on_server(send, client, model_type, query_type):
    send.return_value.json.return_value = {"code": 0, "data": []}

    assert client.list_models(model_type=model_type) == []
    assert send.call_args.args[0].url == f"http://sdk.invalid/api/v1/models?type={query_type}"


@pytest.mark.parametrize("model_type", ["", "unknown", "chat,rerank"])
@patch("requests.Session.send")
def test_list_models_rejects_invalid_filters(send, client, model_type):
    with pytest.raises(ValueError, match="model_type"):
        client.list_models(model_type=model_type)
    send.assert_not_called()


@patch("requests.Session.send")
def test_list_models_reports_api_error(send, client):
    send.return_value.json.return_value = {"code": 403, "message": "Permission denied"}

    with pytest.raises(RuntimeError, match="Permission denied"):
        client.list_models()
