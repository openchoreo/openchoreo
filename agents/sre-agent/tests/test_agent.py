# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for agent wiring (``Agent.create``) and orchestration
(``run_analysis``, ``stream_chat``). The LLM, MCP, and backend are mocked."""

import json
from types import SimpleNamespace
from unittest.mock import AsyncMock, MagicMock, patch

import httpx
import pytest
from langchain_core.messages import AIMessageChunk, ToolMessage

import src.agent.agent as agent_module
from src.agent.agent import Agent, RCA_AGENT, REMED_AGENT, run_analysis, stream_chat
from src.agent.middleware import LoggingMiddleware
from src.agent.tool_registry import TOOLS
from src.helpers import AlertScope
from src.models import RCAReport
from tests.factories import (
    make_alert,
    make_found_answer,
    make_no_root_cause_args,
    make_rca_run,
    make_remediation_result,
)

AUTH = httpx.BasicAuth("user", "pass")
SCOPE = AlertScope(
    namespace="ns",
    project="p",
    project_uid="proj-uid",
    environment="dev",
    environment_uid="env-uid",
    component="c",
    component_uid="comp-uid",
)


def _tool(name):
    return SimpleNamespace(name=name)


def _make_agent(**overrides):
    kwargs = {
        "name": "rca",
        "template": "prompts/x.j2",
        "tools": {"query_traces"},
        "middleware": [LoggingMiddleware],
        "response_format": RCAReport,
        "recursion_limit": 42,
    }
    kwargs.update(overrides)
    return Agent(**kwargs)


# ----------------------------------------------------------- Agent.create


@pytest.mark.asyncio
async def test_create_filters_mcp_tools():
    captured = {}
    fake_agent = MagicMock()
    fake_agent.with_config.return_value = "CONFIGURED"

    def fake_create_agent(**kwargs):
        captured.update(kwargs)
        return fake_agent

    agent_obj = _make_agent(tools={"query_traces", "list_components"})

    with (
        patch("src.agent.agent.MCPClient") as mcp_cls,
        patch("src.agent.agent.create_agent", fake_create_agent),
        patch("src.agent.agent.render", lambda *a, **k: "PROMPT"),
    ):
        mcp_cls.return_value.get_tools = AsyncMock(
            return_value=[
                _tool("query_traces"),
                _tool("query_logs"),
                _tool("list_components"),
            ]
        )
        runnable, logging_mw = await agent_obj.create(auth=AUTH)

    names = [t.name for t in captured["tools"]]
    assert "query_traces" in names  # in the allowlist
    assert "query_logs" not in names  # filtered out
    assert "list_components" in names  # in the allowlist
    assert captured["system_prompt"] == "PROMPT"
    assert runnable == "CONFIGURED"
    assert isinstance(logging_mw, LoggingMiddleware)
    fake_agent.with_config.assert_called_once_with({"recursion_limit": 42})


@pytest.mark.asyncio
@pytest.mark.parametrize(("strict_output", "expected"), [(False, None), (True, True)])
async def test_create_passes_strict_output_to_provider_strategy(strict_output, expected):
    captured = {}

    def fake_create_agent(**kwargs):
        captured.update(kwargs)
        return MagicMock()

    agent_obj = _make_agent(tools=set(), strict_output=strict_output)
    with (
        patch("src.agent.agent.create_agent", fake_create_agent),
        patch("src.agent.agent.render", lambda *a, **k: "PROMPT"),
    ):
        await agent_obj.create(auth=AUTH)

    assert captured["response_format"].schema_spec.strict is expected


def test_rca_agent_asks_for_the_found_report_and_offers_the_no_root_cause_tool():
    assert isinstance(RCA_AGENT.response_format, dict)
    assert set(RCA_AGENT.response_format["properties"]) == {
        "summary",
        "result",
        "investigation_path",
    }
    assert [t.name for t in RCA_AGENT.local_tools] == ["report_no_root_cause"]


@pytest.mark.asyncio
async def test_create_adds_local_tools():
    captured = {}

    def fake_create_agent(**kwargs):
        captured.update(kwargs)
        return MagicMock()

    local = MagicMock()
    local.name = "local_tool"
    agent_obj = _make_agent(tools=set(), local_tools=[local])
    with (
        patch("src.agent.agent.create_agent", fake_create_agent),
        patch("src.agent.agent.render", lambda *a, **k: "PROMPT"),
    ):
        await agent_obj.create(auth=AUTH)

    assert local in captured["tools"]


def test_analysis_agents_use_native_binding_tools():
    expected = {
        TOOLS.LIST_RELEASE_BINDINGS,
        TOOLS.GET_RELEASE_BINDING,
        TOOLS.LIST_RESOURCE_RELEASE_BINDINGS,
        TOOLS.GET_RESOURCE_RELEASE_BINDING,
    }

    assert expected <= RCA_AGENT.tools
    assert expected <= REMED_AGENT.tools


def test_remediation_agent_only_uses_read_tools():
    assert REMED_AGENT.tools == {
        TOOLS.LIST_COMPONENTS,
        TOOLS.GET_COMPONENT,
        TOOLS.GET_RELEASE_LINE,
        TOOLS.LIST_WORKLOADS,
        TOOLS.GET_WORKLOAD,
        TOOLS.LIST_RELEASE_BINDINGS,
        TOOLS.GET_RELEASE_BINDING,
        TOOLS.GET_COMPONENT_RELEASE,
        TOOLS.GET_COMPONENT_RELEASE_SCHEMA,
        TOOLS.LIST_RESOURCE_RELEASE_BINDINGS,
        TOOLS.GET_RESOURCE_RELEASE_BINDING,
    }


@pytest.mark.asyncio
async def test_create_attaches_usage_callback():
    fake_agent = MagicMock()
    fake_agent.with_config.return_value = "CONFIGURED"
    cb = object()
    agent_obj = _make_agent(tools=set())

    with (
        patch("src.agent.agent.create_agent", return_value=fake_agent),
        patch("src.agent.agent.render", lambda *a, **k: "PROMPT"),
        patch("src.agent.agent.MCPClient") as mcp_cls,
    ):
        await agent_obj.create(auth=AUTH, usage_callback=cb)

    mcp_cls.assert_not_called()  # no MCP fetch when tools is empty
    fake_agent.with_config.assert_called_once_with({"recursion_limit": 42, "callbacks": [cb]})


# ------------------------------------------------------------ run_analysis


def _patched_run(rca_results, backend, *, remed_result=None, remed_enabled=False):
    """rca_results: one RCA run result, or a list for consecutive ainvoke calls."""
    fake_rca = MagicMock()
    if isinstance(rca_results, list):
        fake_rca.ainvoke = AsyncMock(side_effect=rca_results)
    else:
        fake_rca.ainvoke = AsyncMock(return_value=rca_results)
    fake_remed = MagicMock()
    fake_remed.ainvoke = AsyncMock(
        return_value={"structured_response": remed_result or make_remediation_result()}
    )
    return (
        patch.object(agent_module.RCA_AGENT, "create", AsyncMock(return_value=(fake_rca, None))),
        patch.object(
            agent_module.REMED_AGENT, "create", AsyncMock(return_value=(fake_remed, None))
        ),
        patch("src.agent.agent.get_report_backend", return_value=backend),
        patch("src.agent.agent.get_oauth2_auth", return_value=MagicMock()),
        patch("src.agent.agent.render", return_value="CONTENT"),
        patch.object(agent_module.settings, "remed_agent", remed_enabled),
    )


@pytest.mark.asyncio
async def test_run_analysis_completes_and_upserts():
    backend = MagicMock()
    backend.upsert_rca_report = AsyncMock(return_value={"result": "created"})
    patches = _patched_run(make_rca_run(make_found_answer()), backend)

    with patches[0], patches[1], patches[2], patches[3], patches[4], patches[5]:
        await run_analysis(report_id="r1", alert_id="a1", alert=make_alert(), scope=SCOPE)

    backend.upsert_rca_report.assert_awaited_once()
    kw = backend.upsert_rca_report.await_args.kwargs
    assert kw["status"] == "completed"
    assert kw["report_id"] == "r1"
    assert kw["project_uid"] == "proj-uid"
    assert kw["report"]["summary"]
    # alert_context is built from the alert, not by the model
    assert kw["report"]["alert_context"]["alert_id"] == "alert-1"
    assert kw["report"]["alert_context"]["trigger_value"] == 95.5
    assert kw["report"]["result"]["type"] == "root_cause_identified"


@pytest.mark.asyncio
async def test_run_analysis_saves_no_root_cause_from_the_tool_call():
    backend = MagicMock()
    backend.upsert_rca_report = AsyncMock(return_value={"result": "created"})
    patches = _patched_run(make_rca_run(no_root_cause=make_no_root_cause_args()), backend)

    with patches[0], patches[1], patches[2], patches[3], patches[4], patches[5]:
        await run_analysis(report_id="r1", alert_id="a1", alert=make_alert(), scope=SCOPE)

    kw = backend.upsert_rca_report.await_args.kwargs
    assert kw["status"] == "completed"
    assert kw["report"]["result"]["type"] == "no_root_cause_identified"
    assert kw["report"]["result"]["outcome"] == "transient"
    assert kw["report"]["alert_context"]["alert_id"] == "alert-1"


@pytest.mark.asyncio
async def test_run_analysis_asks_once_for_a_correction():
    backend = MagicMock()
    backend.upsert_rca_report = AsyncMock(return_value={"result": "created"})
    # A run can end with invalid report_no_root_cause arguments (the tool is return_direct).
    first = make_rca_run(no_root_cause=make_no_root_cause_args(outcome="not-an-outcome"))
    patches = _patched_run([first, make_rca_run(make_found_answer())], backend)

    with patches[0] as create, patches[1], patches[2], patches[3], patches[4], patches[5]:
        await run_analysis(report_id="r1", alert_id="a1", alert=make_alert(), scope=SCOPE)
        fake_rca = create.return_value[0]

    assert fake_rca.ainvoke.await_count == 2
    retry_messages = fake_rca.ainvoke.await_args_list[1].args[0]["messages"]
    assert retry_messages[: len(first["messages"])] == first["messages"]
    assert "could not be saved" in retry_messages[-1]["content"]
    assert backend.upsert_rca_report.await_args.kwargs["status"] == "completed"


@pytest.mark.asyncio
async def test_run_analysis_marks_failed_when_the_correction_is_invalid_too():
    backend = MagicMock()
    backend.upsert_rca_report = AsyncMock()
    invalid = make_rca_run(no_root_cause=make_no_root_cause_args(outcome="not-an-outcome"))
    patches = _patched_run([invalid, invalid], backend)

    with patches[0] as create, patches[1], patches[2], patches[3], patches[4], patches[5]:
        await run_analysis(report_id="r1", alert_id="a1", alert=make_alert(), scope=SCOPE)
        fake_rca = create.return_value[0]

    assert fake_rca.ainvoke.await_count == 2
    assert backend.upsert_rca_report.await_args.kwargs["status"] == "failed"


@pytest.mark.asyncio
async def test_run_analysis_marks_failed_on_timeout():
    backend = MagicMock()
    backend.upsert_rca_report = AsyncMock()
    fake_rca = MagicMock()
    fake_rca.ainvoke = AsyncMock(side_effect=TimeoutError())

    with (
        patch.object(agent_module.RCA_AGENT, "create", AsyncMock(return_value=(fake_rca, None))),
        patch("src.agent.agent.get_report_backend", return_value=backend),
        patch("src.agent.agent.get_oauth2_auth", return_value=MagicMock()),
        patch("src.agent.agent.render", return_value="CONTENT"),
    ):
        await run_analysis(report_id="r1", alert_id="a1", alert={}, scope=SCOPE)

    kw = backend.upsert_rca_report.await_args.kwargs
    assert kw["status"] == "failed"
    assert "timed out" in kw["summary"]


@pytest.mark.asyncio
async def test_run_analysis_marks_failed_on_error():
    backend = MagicMock()
    backend.upsert_rca_report = AsyncMock()
    fake_rca = MagicMock()
    fake_rca.ainvoke = AsyncMock(side_effect=RuntimeError("boom"))

    with (
        patch.object(agent_module.RCA_AGENT, "create", AsyncMock(return_value=(fake_rca, None))),
        patch("src.agent.agent.get_report_backend", return_value=backend),
        patch("src.agent.agent.get_oauth2_auth", return_value=MagicMock()),
        patch("src.agent.agent.render", return_value="CONTENT"),
    ):
        await run_analysis(report_id="r1", alert_id="a1", alert={}, scope=SCOPE)

    kw = backend.upsert_rca_report.await_args.kwargs
    assert kw["status"] == "failed"
    assert "failed" in kw["summary"].lower()


@pytest.mark.asyncio
async def test_run_analysis_enriches_with_remediation_when_enabled():
    backend = MagicMock()
    backend.upsert_rca_report = AsyncMock(return_value={"result": "created"})
    remed = make_remediation_result()
    patches = _patched_run(
        make_rca_run(make_found_answer()), backend, remed_result=remed, remed_enabled=True
    )

    with patches[0], patches[1], patches[2], patches[3], patches[4], patches[5]:
        await run_analysis(report_id="r1", alert_id="a1", alert=make_alert(), scope=SCOPE)

    saved = backend.upsert_rca_report.await_args.kwargs["report"]
    actions = saved["result"]["recommendations"]["recommended_actions"]
    assert actions[0]["description"] == remed.recommended_actions[0].description


# ------------------------------------------------------------- stream_chat


@pytest.mark.asyncio
async def test_stream_chat_emits_error_on_failure():
    with patch.object(
        agent_module.CHAT_AGENT, "create", AsyncMock(side_effect=RuntimeError("boom"))
    ):
        events = [
            json.loads(line)
            async for line in stream_chat(messages=[{"role": "user", "content": "hi"}], token="t")
        ]

    assert len(events) == 1
    assert events[0]["type"] == "error"


@pytest.mark.asyncio
async def test_stream_chat_streams_message_and_done():
    payload = '{"message": "Hello"}'

    class FakeChunk:
        content = payload
        content_blocks = [{"type": "text", "text": payload}]

    async def fake_astream(*args, **kwargs):
        yield (FakeChunk(), {})

    fake_agent = MagicMock()
    fake_agent.astream = fake_astream

    with patch.object(
        agent_module.CHAT_AGENT, "create", AsyncMock(return_value=(fake_agent, None))
    ):
        events = [
            json.loads(line)
            async for line in stream_chat(messages=[{"role": "user", "content": "hi"}], token="t")
        ]

    types = [e["type"] for e in events]
    assert "message_chunk" in types
    assert events[-1]["type"] == "done"
    assert events[-1]["message"] == "Hello"


@pytest.mark.asyncio
async def test_stream_chat_streams_list_content_and_skips_tool_messages():
    payload = '{"message": "Hello"}'

    async def fake_astream(*args, **kwargs):
        yield (ToolMessage(content='{"message": "tool output"}', tool_call_id="call-1"), {})
        yield (AIMessageChunk(content=[{"type": "text", "text": payload, "index": 0}]), {})

    fake_agent = MagicMock()
    fake_agent.astream = fake_astream

    with patch.object(
        agent_module.CHAT_AGENT, "create", AsyncMock(return_value=(fake_agent, None))
    ):
        events = [
            json.loads(line)
            async for line in stream_chat(messages=[{"role": "user", "content": "hi"}], token="t")
        ]

    assert events[-1]["type"] == "done"
    assert events[-1]["message"] == "Hello"
