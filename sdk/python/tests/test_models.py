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
from ragflow_sdk.ragflow import RAGFlowError


@pytest.fixture
def client():
    return RAGFlow("unit-token", "http://sdk.invalid")


@pytest.fixture
def active_model():
    return {
        "tenant_id": "tenant-1",
        "provider_id": "provider-1",
        "provider_name": "A",
        "instance_id": "instance-1",
        "instance_name": "primary",
        "instance_status": "active",
        "model_id": "model-1",
        "name": "example",
        "status": "active",
        "model_type": ["chat", "vlm"],
    }


@patch("requests.Session.send")
def test_list_models_preserves_instances_and_types(send, client, active_model):
    backup = {**active_model, "model_id": "model-2", "instance_id": "instance-2", "instance_name": "backup", "model_type": ["chat"]}
    builtin = {"name": "tei", "provider_name": "Builtin", "tenant_id": "tenant-1", "provider_id": "", "instance_id": "", "model_type": ["embedding"]}
    local = {
        "name": "deepdoc",
        "provider_name": "DeepDoc",
        "tenant_id": "",
        "provider_id": "builtin-deepdoc-provider",
        "instance_id": "builtin-inmemory",
        "status": "active",
        "model_type": ["ocr"],
    }
    send.return_value.json.return_value = {"code": 0, "data": [active_model, builtin, local, backup]}

    assert client.list_models() == [active_model, backup]
    send.assert_called_once()
    request = send.call_args.args[0]
    assert (request.method, request.url) == ("GET", "http://sdk.invalid/api/v1/models")
    assert request.headers["Authorization"] == "Bearer unit-token"


@pytest.mark.parametrize(
    ("field", "value"),
    [
        ("status", "inactive"),
        ("instance_status", "inactive"),
        ("tenant_id", ""),
        ("provider_id", ""),
        ("instance_id", ""),
    ],
)
@patch("requests.Session.send")
def test_list_models_excludes_unconfigured_or_disabled_models(send, client, active_model, field, value):
    send.return_value.json.return_value = {"code": 0, "data": [{**active_model, field: value}]}

    assert client.list_models(model_type="chat") == []
    assert send.call_args.args[0].url == "http://sdk.invalid/api/v1/models?type=chat"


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

    with pytest.raises(RAGFlowError, match="Permission denied"):
        client.list_models()


@patch("requests.Session.send")
def test_list_models_reports_api_error_without_message(send, client):
    send.return_value.json.return_value = {"code": 403}

    with pytest.raises(RAGFlowError):
        client.list_models()
