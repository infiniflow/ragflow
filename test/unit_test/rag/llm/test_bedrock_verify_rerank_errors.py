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
"""The Bedrock credential errors through the supported verification entry point.

The drivers raise a named error before boto3 is reached, but the model-settings
verify button does not call the drivers: it calls
``provider_api_service.verify_api_key``. The embedding and chat branches wrapped
driver construction in ``try/except``; the rerank branch did not, so the guard's
error escaped the service and the REST layer answered ``Internal server error``
instead of the message the operator needed.
"""

import importlib.util
import json
import sys
from pathlib import Path
from types import ModuleType, SimpleNamespace
from unittest.mock import MagicMock, patch

import pytest

from rag.llm.rerank_model import BedrockRerank

pytestmark = pytest.mark.p2

PROVIDER = "Bedrock"
MODEL = "amazon.rerank-v1:0"
MODEL_INFO = [{"model_type": ["rerank"], "model_name": MODEL}]


def _key(**overrides):
    key = {
        "auth_mode": "access_key_secret",
        "bedrock_region": "eu-central-1",
        "bedrock_ak": "AKIA_TEST",
        "bedrock_sk": "secret_test",
    }
    key.update(overrides)
    return json.dumps(key)


def _stub(monkeypatch, name, **attrs):
    mod = ModuleType(name)
    for key, value in attrs.items():
        setattr(mod, key, value)
    monkeypatch.setitem(sys.modules, name, mod)
    if "." in name:
        parent_name, _, child_name = name.rpartition(".")
        parent_mod = sys.modules.get(parent_name)
        if parent_mod is not None:
            monkeypatch.setattr(parent_mod, child_name, mod, raising=False)
    return mod


def _load_service(monkeypatch):
    """Load provider_api_service with the Bedrock rerank driver bound."""

    _stub(
        monkeypatch,
        "common.settings",
        FACTORY_LLM_INFOS=[{"name": PROVIDER, "llm": [{"model_type": ["rerank"], "llm_name": MODEL}], "url": ""}],
    )
    _stub(monkeypatch, "api.db.db_models", DB=SimpleNamespace())
    _stub(
        monkeypatch,
        "api.db.joint_services.tenant_model_service",
        resolve_model_config=lambda *_a, **_k: {},
        delete_models_by_instance_ids=lambda *_a, **_k: None,
        delete_instances_by_provider_ids=lambda *_a, **_k: None,
    )
    _stub(
        monkeypatch,
        "api.db.services.tenant_model_provider_service",
        TenantModelProviderService=SimpleNamespace(get_by_id=lambda _id: (False, None)),
    )
    _stub(monkeypatch, "api.db.services.tenant_model_instance_service", TenantModelInstanceService=SimpleNamespace())
    _stub(monkeypatch, "api.db.services.tenant_model_service", TenantModelService=SimpleNamespace())
    _stub(
        monkeypatch,
        "api.utils.model_utils",
        get_model_type_human=lambda *_a, **_k: "",
        calculate_model_type=lambda *_a, **_k: 0,
        normalize_model_types=lambda model_types: [model_types] if isinstance(model_types, str) else list(model_types or []),
    )
    _stub(
        monkeypatch,
        "rag.llm",
        ChatModel={},
        CvModel={},
        EmbeddingModel={},
        ModelMeta={},
        OcrModel={},
        RerankModel={PROVIDER: BedrockRerank},
        Seq2txtModel={},
        TTSModel={},
    )

    repo_root = Path(__file__).resolve().parents[4]
    module_path = repo_root / "api" / "apps" / "services" / "provider_api_service.py"
    spec = importlib.util.spec_from_file_location("test_provider_api_service_verify_rerank_mod", module_path)
    module = importlib.util.module_from_spec(spec)
    monkeypatch.setitem(sys.modules, "test_provider_api_service_verify_rerank_mod", module)
    spec.loader.exec_module(module)
    return module


@pytest.mark.asyncio
async def test_missing_access_key_halves_name_the_fields_instead_of_raising(monkeypatch):
    """A rerank key missing bedrock_ak/bedrock_sk returns the guard message.

    Before the fix the ValueError escaped verify_api_key and the REST layer
    turned it into "Internal server error", so the operator never saw which
    field was missing.
    """

    module = _load_service(monkeypatch)
    with patch("boto3.client") as client_factory:
        ok, message, result = await module.verify_api_key(
            PROVIDER, _key(bedrock_ak="", bedrock_sk=""), model_info=MODEL_INFO
        )
        client_factory.assert_not_called()

    assert ok is False
    assert "bedrock_ak" in message
    assert "bedrock_sk" in message
    assert MODEL in message
    assert "Internal server error" not in message
    assert result[MODEL] == module.ModelVerifyStatusEnum.FAIL.value


@pytest.mark.asyncio
async def test_iam_role_without_an_arn_names_the_arn_field(monkeypatch):
    module = _load_service(monkeypatch)
    with patch("boto3.client") as client_factory:
        ok, message, result = await module.verify_api_key(
            PROVIDER, _key(auth_mode="iam_role", aws_role_arn=""), model_info=MODEL_INFO
        )
        client_factory.assert_not_called()

    assert ok is False
    assert "aws_role_arn" in message
    assert "Internal server error" not in message
    assert result[MODEL] == module.ModelVerifyStatusEnum.FAIL.value


@pytest.mark.asyncio
async def test_assume_role_failure_names_the_role_and_region(monkeypatch):
    module = _load_service(monkeypatch)
    sts = MagicMock()
    sts.assume_role.side_effect = RuntimeError("AccessDenied")
    with patch("boto3.client", return_value=sts):
        ok, message, result = await module.verify_api_key(
            PROVIDER, _key(auth_mode="iam_role", aws_role_arn="arn:aws:iam::1:role/r"), model_info=MODEL_INFO
        )

    assert ok is False
    assert "arn:aws:iam::1:role/r" in message
    assert "eu-central-1" in message
    assert "AccessDenied" in message
    assert "Internal server error" not in message
    assert result[MODEL] == module.ModelVerifyStatusEnum.FAIL.value


@pytest.mark.asyncio
async def test_a_working_rerank_key_still_reaches_the_similarity_check(monkeypatch):
    """The guard must not swallow a healthy key: the check still runs."""

    module = _load_service(monkeypatch)
    driver = MagicMock()
    driver.similarity.return_value = ([0.5], 1)
    factory = MagicMock(return_value=driver)
    monkeypatch.setitem(module.RerankModel, PROVIDER, factory)

    with patch("boto3.client") as client_factory:
        ok, message, result = await module.verify_api_key(PROVIDER, _key(), model_info=MODEL_INFO)
        client_factory.assert_not_called()

    assert ok is True, message
    assert result[MODEL] == module.ModelVerifyStatusEnum.SUCCESS.value
    driver.similarity.assert_called_once()
