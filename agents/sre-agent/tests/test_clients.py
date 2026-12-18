# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for the LLM factory, bearer auth, MCP client, and OpenChoreo API client."""

from unittest.mock import AsyncMock, patch

import httpx
import pytest

import common.llm_auth as llm_auth
import src.clients.llm as llm
from common.auth.bearer import BearerTokenAuth
from src.clients import openchoreo_api
from src.clients.mcp import MCPClient

AUTH = httpx.BasicAuth("user", "pass")


def test_get_model_caches_by_args(monkeypatch):
    calls = []

    def fake_init(model, api_key, **kwargs):
        calls.append((model, api_key))
        return object()

    monkeypatch.setattr(llm, "init_chat_model", fake_init)

    a = llm.get_model("openai:gpt-4o-mini", "k1")
    b = llm.get_model("openai:gpt-4o-mini", "k1")
    c = llm.get_model("openai:gpt-4o-mini", "k2")

    assert a is b
    assert a is not c
    assert calls == [("openai:gpt-4o-mini", "k1"), ("openai:gpt-4o-mini", "k2")]


def test_get_model_passes_a_token_provider_with_azure_auth(monkeypatch):
    calls = []

    def fake_init(model, api_key, **kwargs):
        calls.append(api_key)
        return object()

    monkeypatch.setattr(llm, "init_chat_model", fake_init)
    monkeypatch.setattr(llm.settings, "llm_auth", "azure")
    monkeypatch.setattr(llm_auth, "_azure_token_provider", lambda scope: f"provider:{scope}")

    llm.get_model("openai:gpt-4o-mini", "unused-key")

    assert calls == ["provider:https://cognitiveservices.azure.com/.default"]


@pytest.mark.parametrize(
    ("model", "base_url", "env_base_url", "expected"),
    [
        ("openai:gpt-4o-mini", "", None, True),
        ("gpt-4o-mini", "", None, True),  # no prefix means OpenAI
        ("anthropic:claude-sonnet-5-5", "", None, False),
        ("openai:gpt-4o-mini", "http://gateway:8080/v1", None, False),
        ("openai:gpt-4o-mini", "", "http://proxy/v1", False),
    ],
)
def test_uses_openai_strict_output(monkeypatch, model, base_url, env_base_url, expected):
    monkeypatch.setattr(llm.settings, "rca_llm_base_url", base_url)
    monkeypatch.delenv("OPENAI_API_BASE", raising=False)
    monkeypatch.delenv("OPENAI_BASE_URL", raising=False)
    if env_base_url:
        monkeypatch.setenv("OPENAI_BASE_URL", env_base_url)
    assert llm.uses_openai_strict_output(model) is expected


def test_sync_auth_flow_sets_bearer_header():
    out = next(BearerTokenAuth("tok").sync_auth_flow(httpx.Request("GET", "http://x")))
    assert out.headers["Authorization"] == "Bearer tok"


@pytest.mark.asyncio
async def test_async_auth_flow_sets_bearer_header():
    gen = BearerTokenAuth("tok").async_auth_flow(httpx.Request("GET", "http://x"))
    out = await gen.__anext__()
    assert out.headers["Authorization"] == "Bearer tok"


@pytest.mark.asyncio
async def test_mcp_get_tools_returns_tools_on_success():
    with patch("src.clients.mcp.MultiServerMCPClient") as mock_cls:
        mock_cls.return_value.get_tools = AsyncMock(return_value=["tool-a", "tool-b"])
        client = MCPClient(auth=AUTH)
        assert await client.get_tools() == ["tool-a", "tool-b"]


@pytest.mark.asyncio
async def test_mcp_get_tools_wraps_failure_in_runtime_error():
    with patch("src.clients.mcp.MultiServerMCPClient") as mock_cls:
        mock_cls.return_value.get_tools = AsyncMock(side_effect=Exception("boom"))
        client = MCPClient(auth=AUTH)
        with pytest.raises(RuntimeError, match="Failed to fetch tools"):
            await client.get_tools()


@pytest.mark.asyncio
async def test_openchoreo_api_get_returns_json_with_base_url_and_headers():
    captured = {}

    class FakeResponse:
        def raise_for_status(self):
            pass

        def json(self):
            return {"ok": True}

    class FakeClient:
        def __init__(self, *args, **kwargs):
            pass

        async def __aenter__(self):
            return self

        async def __aexit__(self, *args):
            return False

        async def get(self, url, headers=None, params=None, auth=None):
            captured["url"] = url
            captured["headers"] = headers
            return FakeResponse()

    with patch("src.clients.openchoreo_api.httpx.AsyncClient", FakeClient):
        result = await openchoreo_api.get("/namespaces/ns/projects/p", AUTH)

    assert result == {"ok": True}
    assert captured["url"].endswith("/api/v1/namespaces/ns/projects/p")
    assert captured["headers"] == {"X-Use-OpenAPI": "true"}


@pytest.mark.asyncio
async def test_openchoreo_api_get_propagates_http_errors():
    class FakeResponse:
        def raise_for_status(self):
            raise httpx.HTTPStatusError("boom", request=None, response=None)

        def json(self):
            return {}

    class FakeClient:
        def __init__(self, *args, **kwargs):
            pass

        async def __aenter__(self):
            return self

        async def __aexit__(self, *args):
            return False

        async def get(self, *args, **kwargs):
            return FakeResponse()

    with (
        patch("src.clients.openchoreo_api.httpx.AsyncClient", FakeClient),
        pytest.raises(httpx.HTTPStatusError),
    ):
        await openchoreo_api.get("/x", AUTH)
