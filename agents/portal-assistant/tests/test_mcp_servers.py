# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for which MCP servers MCPClient registers."""

from common.auth.bearer import BearerTokenAuth
from src.clients import mcp as mcp_module

_URL = "http://backstage:7007/api/mcp-actions/v1/check-authoring"


def _backstage_auth(client):
    return client._clients["backstage"].connections["backstage"]["auth"]


def test_backstage_server_skipped_when_url_empty(monkeypatch):
    monkeypatch.setattr(mcp_module.settings, "backstage_mcp_url", "")

    client = mcp_module.MCPClient(auth=BearerTokenAuth("user-token"))

    assert "backstage" not in client._clients


def test_backstage_server_skipped_when_token_empty(monkeypatch):
    monkeypatch.setattr(mcp_module.settings, "backstage_mcp_url", _URL)
    monkeypatch.setattr(mcp_module.settings, "backstage_mcp_token", "  ")

    client = mcp_module.MCPClient(auth=BearerTokenAuth("user-token"))

    assert "backstage" not in client._clients


def test_backstage_server_uses_static_token_not_user_token(monkeypatch):
    monkeypatch.setattr(mcp_module.settings, "backstage_mcp_url", _URL)
    monkeypatch.setattr(mcp_module.settings, "backstage_mcp_token", "static-dev-token")

    client = mcp_module.MCPClient(auth=BearerTokenAuth("user-token"))

    assert client._clients["backstage"].connections["backstage"]["url"] == _URL
    assert _backstage_auth(client)._token == "static-dev-token"
    # The other servers keep the user's token.
    assert client._clients["openchoreo"].connections["openchoreo"]["auth"]._token == "user-token"

