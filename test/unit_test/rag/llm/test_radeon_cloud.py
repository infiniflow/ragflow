import json
from pathlib import Path
from unittest.mock import AsyncMock, MagicMock, patch

import httpx
import pytest

from rag.llm import cv_model
from rag.llm.chat_model import RadeonCloudChat
from rag.llm.model_meta import RadeonCloud


def test_radeon_cloud_provider_registration_and_defaults():
    assert RadeonCloudChat._FACTORY_NAME == RadeonCloud._FACTORY_NAME == "Radeon Cloud"
    factories = json.loads((Path(__file__).resolve().parents[4] / "conf/llm_factories.json").read_text())["factory_llm_infos"]
    factory = next(factory for factory in factories if factory["name"] == "Radeon Cloud")

    chat = RadeonCloudChat("test-key", "model-id", None)
    assert chat.base_url == "https://developer.amd.com.cn/radeon/api/v1"
    assert factory["url"] == chat.base_url
    assert str(chat.async_client.base_url).rstrip("/") == chat.base_url


def test_radeon_cloud_model_catalog_uses_reported_modalities():
    """The names give no hint: Qwen4-35B-A3B takes images, d3 and Clef are decision services."""

    def entry(model_id, context_length, input_modalities, output_modalities):
        return {
            "id": model_id,
            "context_length": context_length,
            "architecture": {"input_modalities": input_modalities, "output_modalities": output_modalities},
        }

    provider = RadeonCloud(api_key="test-key")
    assert provider._get_model_list_url() == "https://developer.amd.com.cn/radeon/api/v1/models"
    assert provider._format_model_list(
        {
            "data": [
                entry("Clef", 0, ["text", "image"], ["decision"]),
                entry("d3", 0, ["text", "image"], ["decision"]),
                entry("DeepSeek-V4-Flash", 1048576, ["text"], ["text"]),
                entry("Qwen4-35B-A3B", 1048576, ["text", "image"], ["text"]),
            ]
        }
    ) == [
        {"name": "DeepSeek-V4-Flash", "model_types": ["chat"], "features": [], "max_tokens": 1048576},
        {"name": "Qwen4-35B-A3B", "model_types": ["chat", "vision"], "features": [], "max_tokens": 1048576},
    ]


async def test_radeon_cloud_model_list_request_sends_key_and_source():
    resp = MagicMock()
    resp.status = 200
    resp.json = AsyncMock(return_value={"data": []})
    captured_headers = {}

    def capture_get(url, headers=None):
        captured_headers.update(headers or {})
        return MagicMock(__aenter__=AsyncMock(return_value=resp), __aexit__=AsyncMock(return_value=None))

    session = MagicMock()
    session.get.side_effect = capture_get
    session_cls = MagicMock()
    session_cls.__aenter__ = AsyncMock(return_value=session)
    session_cls.__aexit__ = AsyncMock(return_value=None)

    with patch("rag.llm.model_meta.aiohttp.ClientSession", return_value=session_cls):
        await RadeonCloud(api_key="rc-test").get_model_list()

    assert captured_headers == {"Authorization": "Bearer rc-test", "X-Source": "ragflow"}


@pytest.mark.asyncio
async def test_radeon_cloud_chat_request():
    def respond(request):
        assert str(request.url) == "https://developer.amd.com.cn/radeon/api/v1/chat/completions"
        assert request.headers["Authorization"] == "Bearer rc-test"
        assert request.headers["X-Source"] == "ragflow"
        assert json.loads(request.content)["model"] == "DeepSeek-V4-Flash"
        return httpx.Response(
            200,
            json={
                "id": "test",
                "object": "chat.completion",
                "created": 0,
                "model": "DeepSeek-V4-Flash",
                "choices": [{"index": 0, "message": {"role": "assistant", "content": "Hello"}, "finish_reason": "stop"}],
                "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
            },
        )

    chat = RadeonCloudChat("rc-test", "DeepSeek-V4-Flash")
    async with httpx.AsyncClient(transport=httpx.MockTransport(respond)) as client:
        chat.async_client = chat.async_client.with_options(http_client=client)
        answer, tokens = await chat.async_chat("", [{"role": "user", "content": "Hi"}])
    assert answer == "Hello"
    assert tokens == 2


def test_radeon_cloud_image_to_text_request():
    def respond(request):
        assert str(request.url) == "https://developer.amd.com.cn/radeon/api/v1/chat/completions"
        assert request.headers["Authorization"] == "Bearer rc-test"
        assert request.headers["X-Source"] == "ragflow"
        payload = json.loads(request.content)
        assert payload["model"] == "Qwen4-35B-A3B"
        assert [part["type"] for part in payload["messages"][0]["content"]] == ["text", "image_url"]
        return httpx.Response(
            200,
            json={
                "id": "test",
                "object": "chat.completion",
                "created": 0,
                "model": "Qwen4-35B-A3B",
                "choices": [{"index": 0, "message": {"role": "assistant", "content": "A chart"}, "finish_reason": "stop"}],
                "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
            },
        )

    assert cv_model.RadeonCloudCV._FACTORY_NAME == "Radeon Cloud"
    vision = cv_model.RadeonCloudCV("rc-test", "Qwen4-35B-A3B", base_url=None)
    with httpx.Client(transport=httpx.MockTransport(respond)) as client:
        vision.client = vision.client.with_options(http_client=client)
        description, tokens = vision.describe(b"\x89PNG\r\n\x1a\n")
    assert description == "A chart"
    assert tokens == 2
