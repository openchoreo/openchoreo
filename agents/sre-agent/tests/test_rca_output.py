# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for what the RCA agent asks the model for, and how the answer becomes an RCAReport."""

import json

import pytest
from langchain.agents import create_agent
from langchain.agents.structured_output import ProviderStrategy, StructuredOutputValidationError
from langchain_core.language_models.fake_chat_models import GenericFakeChatModel
from langchain_core.messages import AIMessage, HumanMessage, ToolMessage
from langchain_core.tools import tool

from src.agent.middleware import RCAFinishMiddleware
from src.agent.rca_output import NO_ROOT_CAUSE, InvalidRCAOutput, build_alert_context, to_rca_report
from src.helpers import AlertScope
from src.models.rca_llm_schema import (
    NO_ROOT_CAUSE_TOOL,
    NoRootCauseIdentifiedReport,
    found_report_schema,
)
from src.models.rca_report import (
    LogEvidence,
    MetricEvidence,
    NoRootCauseIdentified,
    NoRootCauseOutcome,
    RCAReport,
    RootCauseIdentified,
    TraceEvidence,
)
from tests.factories import (
    make_alert,
    make_found_answer,
    make_no_root_cause_args,
    make_rca_run,
)

SCOPE = AlertScope(
    namespace="ns",
    project="my-project",
    project_uid="proj-uid",
    environment="development",
    environment_uid="env-uid",
    component="my-service",
    component_uid="comp-uid",
)
RULE_KEYWORDS = ("minItems", "maxItems", "enum", "const")


def _ctx():
    return build_alert_context(make_alert(), SCOPE)


def _walk(node):
    if isinstance(node, dict):
        yield node
        for v in node.values():
            yield from _walk(v)
    elif isinstance(node, list):
        for v in node:
            yield from _walk(v)


def _inline(node, defs):
    """The schema with every $ref replaced by a copy of its definition."""
    if isinstance(node, dict):
        if "$ref" in node:
            target = defs[node["$ref"].split("/")[-1]]
            node = {**target, **{k: v for k, v in node.items() if k != "$ref"}}
        return {k: _inline(v, defs) for k, v in node.items() if k != "$defs"}
    if isinstance(node, list):
        return [_inline(v, defs) for v in node]
    return node


def _field_rules(spec):
    """The rule keywords of one field, including those of the enums or lists it uses, but not
    those of nested objects (each object is collected on its own)."""
    found = []
    for k in RULE_KEYWORDS:
        if k in spec:
            found.append((k, json.dumps(spec[k], sort_keys=True)))
    for key in ("items", "anyOf", "oneOf", "allOf"):
        children = spec.get(key)
        for child in children if isinstance(children, list) else [children] if children else []:
            if "properties" not in child:
                found.extend(_field_rules(child))
    return sorted(found)


def _rules(schema):
    """{(object title, field): rules} for every object in the schema, with $refs inlined, so a
    rule is found whether it sits on the field or on the enum or model the field points to."""
    rules = {}
    for node in _walk(_inline(schema, schema.get("$defs", {}))):
        if "properties" in node:
            for field, spec in node["properties"].items():
                rules[(node.get("title", "<untitled>"), field)] = _field_rules(spec)
    return rules


# ---------------------------------------------------------------- schema


@pytest.mark.parametrize("strict", [False, True])
def test_found_schema_keeps_every_rule_of_the_original_classes(strict):
    original = _rules(RCAReport.model_json_schema())
    found = _rules(found_report_schema(strict=strict))
    # The root is the found report: alert_context is left to code, result is narrowed.
    assert found[("RCAReport", "summary")] == original[("RCAReport", "summary")]
    path = ("RCAReport", "investigation_path")
    assert found[path] == original[path]
    models = {title for title, _ in found} - {"RCAReport"}
    assert {"RootCauseIdentified", "RootCause", "Finding", "LogEvidence"} <= models
    for key, rules in original.items():
        if key[0] in models:
            assert found.get(key) == rules, key  # no field and no rule of these models dropped


def test_rule_check_sees_enum_rules():
    # The enums sit on their own definitions; the check must still compare them.
    rules = _rules(RCAReport.model_json_schema())
    assert ("enum", json.dumps(["high", "medium", "low"])) in rules[("RootCause", "confidence")]


def test_found_schema_keeps_the_evidence_union_as_any_of():
    finding = found_report_schema()["$defs"]["Finding"]["properties"]["evidence"]
    assert sorted(alt["$ref"].split("/")[-1] for alt in finding["anyOf"]) == [
        "LogEvidence",
        "MetricEvidence",
        "TraceEvidence",
    ]


def test_found_schema_is_the_found_branch_without_alert_context():
    schema = found_report_schema()
    assert set(schema["properties"]) == {"summary", "result", "investigation_path"}
    assert schema["properties"]["result"]["$ref"].endswith("/RootCauseIdentified")
    assert "NoRootCauseIdentified" not in schema["$defs"]


@pytest.mark.parametrize("strict", [False, True])
def test_found_schema_has_no_one_of_and_every_property_required(strict):
    for node in _walk(found_report_schema(strict=strict)):
        assert "oneOf" not in node and "discriminator" not in node
        if "properties" in node:
            assert set(node["required"]) == set(node["properties"])


def test_strict_schema_meets_openai_strict_rules():
    for node in _walk(found_report_schema(strict=True)):
        assert "default" not in node
        if "$ref" in node:
            assert len(node) == 1, f"$ref with sibling keywords: {sorted(node)}"
        if "properties" in node:
            assert node["additionalProperties"] is False


def test_schema_is_a_fresh_copy():
    found_report_schema()["properties"].clear()
    assert found_report_schema()["properties"]


def test_no_root_cause_tool_ends_the_run_and_takes_the_none_branch_fields():
    assert NO_ROOT_CAUSE.name == NO_ROOT_CAUSE_TOOL
    assert NO_ROOT_CAUSE.return_direct is True
    assert NO_ROOT_CAUSE.args_schema is NoRootCauseIdentifiedReport
    fields = set(NoRootCauseIdentifiedReport.model_fields)
    assert {"outcome", "explanation", "recommendations"} <= fields
    assert {"summary", "investigation_path"} <= fields
    outcome = NoRootCauseIdentifiedReport.model_json_schema()["$defs"]["NoRootCauseOutcome"]
    assert outcome["enum"] == [o.value for o in NoRootCauseOutcome]


# ---------------------------------------------------------------- alert context


def test_alert_context_comes_from_alert_and_scope():
    ctx = _ctx()
    assert ctx.alert_id == "alert-1"
    assert ctx.alert_name == "High CPU"
    assert ctx.severity == "critical"
    assert ctx.trigger_value == 95.5  # the observer sends the value as a string
    assert ctx.source_metric == "cpu_usage"
    assert ctx.condition is not None and ctx.condition.threshold == 90
    assert (ctx.component, ctx.project, ctx.environment) == (
        "my-service",
        "my-project",
        "development",
    )


@pytest.mark.parametrize("value", ["", None, "n/a"])
def test_alert_context_trigger_value_falls_back_to_zero(value):
    assert build_alert_context(make_alert(value=value), SCOPE).trigger_value == 0.0


def test_alert_context_for_manual_rca_has_no_condition():
    alert = make_alert(
        value=0, rule={"name": "manual-rca-trigger", "severity": "info", "condition": None}
    )
    ctx = build_alert_context(alert, SCOPE)
    assert ctx.condition is None
    assert ctx.source_type is None


def test_alert_context_accepts_a_pydantic_alert():
    from src.api.agent_routes import AlertContext

    ctx = build_alert_context(AlertContext.model_validate(make_alert()), SCOPE)
    assert ctx.alert_id == "alert-1"
    assert ctx.trigger_value == 95.5


# ---------------------------------------------------------------- mapping


def test_found_report_maps_to_root_cause_identified():
    report = to_rca_report(make_rca_run(make_found_answer()), _ctx())
    assert isinstance(report.result, RootCauseIdentified)
    evidence = [f.evidence for f in report.result.root_causes[0].supporting_findings]
    assert [type(e) for e in evidence] == [LogEvidence, MetricEvidence, TraceEvidence]
    assert report.alert_context == _ctx()


def test_empty_strings_become_none_where_the_report_allows_none():
    report = to_rca_report(make_rca_run(make_found_answer()), _ctx())
    trace = report.result.root_causes[0].supporting_findings[2].evidence
    assert trace.span_id is None and trace.error_message is None and trace.repetition is None
    assert report.result.timeline[0].component is None
    assert report.investigation_path[0].rationale is None


def test_no_root_cause_call_maps_to_no_root_cause_identified():
    report = to_rca_report(make_rca_run(no_root_cause=make_no_root_cause_args()), _ctx())
    assert isinstance(report.result, NoRootCauseIdentified)
    assert report.result.outcome == NoRootCauseOutcome.TRANSIENT
    assert report.result.recommendations is None
    assert report.summary.startswith("A single latency spike")
    assert report.alert_context == _ctx()


def test_no_root_cause_call_keeps_recommendations():
    recs = {
        "recommended_actions": [],
        "observability_recommendations": [{"description": "Alert on p95 latency"}],
    }
    args = make_no_root_cause_args(recommendations=recs)
    report = to_rca_report(make_rca_run(no_root_cause=args), _ctx())
    assert report.result.recommendations.observability_recommendations[0].description == (
        "Alert on p95 latency"
    )


def test_the_last_no_root_cause_call_wins():
    run = make_rca_run(no_root_cause=make_no_root_cause_args(outcome="bogus"))
    later = make_rca_run(no_root_cause=make_no_root_cause_args(outcome="insufficient_data"))
    run["messages"] += later["messages"][1:]
    assert to_rca_report(run, _ctx()).result.outcome == NoRootCauseOutcome.INSUFFICIENT_DATA


def test_report_round_trips_through_json():
    report = to_rca_report(make_rca_run(make_found_answer()), _ctx())
    assert RCAReport.model_validate(json.loads(report.model_dump_json())) == report


def test_run_without_a_report_or_a_call_raises():
    with pytest.raises(InvalidRCAOutput, match="neither the report nor"):
        to_rca_report(make_rca_run(), _ctx())


@pytest.mark.parametrize(
    "overrides",
    [{"outcome": "not_a_reason"}, {"investigation_path": []}, {"explanation": None}],
)
def test_invalid_no_root_cause_arguments_raise(overrides):
    run = make_rca_run(no_root_cause=make_no_root_cause_args(**overrides))
    with pytest.raises(InvalidRCAOutput, match="invalid report_no_root_cause arguments"):
        to_rca_report(run, _ctx())


def test_found_report_breaking_an_original_rule_raises():
    # Without strict output (gateways) nothing stops the model from sending an empty list.
    answer = make_found_answer()
    answer["result"]["root_causes"][0]["supporting_findings"][0]["evidence"]["log_lines"] = []
    with pytest.raises(InvalidRCAOutput, match="not a valid report"):
        to_rca_report(make_rca_run(answer), _ctx())


# --- How a run finishes (RCAFinishMiddleware) -------------------------------------------------


class _FakeModel(GenericFakeChatModel):
    """Replays the given AIMessages; tool binding is a no-op."""

    def bind_tools(self, tools, **kwargs):
        return self


@tool
def _other_tool(note: str) -> str:
    """Another tool the model may call in the same turn."""
    return "ok"


def _no_root_cause_call(call_id="nrc-1"):
    return {"name": NO_ROOT_CAUSE_TOOL, "args": make_no_root_cause_args(), "id": call_id}


async def _run_agent(*turns):
    model = _FakeModel(messages=iter(turns))
    agent = create_agent(
        model=model,
        tools=[_other_tool, NO_ROOT_CAUSE],
        middleware=[RCAFinishMiddleware()],
        response_format=ProviderStrategy(found_report_schema()),
    )
    return await agent.ainvoke({"messages": [{"role": "user", "content": "investigate"}]})


async def test_run_ends_when_no_root_cause_is_called_with_another_tool():
    # The second turn must never be requested: had it run, its found report would win.
    result = await _run_agent(
        AIMessage(
            content="",
            tool_calls=[
                {"name": "_other_tool", "args": {"note": "todos done"}, "id": "t-1"},
                _no_root_cause_call(),
            ],
        ),
        AIMessage(content=json.dumps(make_found_answer())),
    )
    assert result.get("structured_response") is None
    assert sum(isinstance(m, AIMessage) for m in result["messages"]) == 1
    assert to_rca_report(result, _ctx()).result.type == "no_root_cause_identified"


async def test_run_ends_when_no_root_cause_is_called_alone():
    result = await _run_agent(AIMessage(content="", tool_calls=[_no_root_cause_call()]))
    assert to_rca_report(result, _ctx()).result.type == "no_root_cause_identified"


async def test_exit_middleware_ends_after_a_no_root_cause_turn():
    messages = [
        HumanMessage("investigate"),
        AIMessage(content="", tool_calls=[_no_root_cause_call()]),
        ToolMessage("Recorded.", tool_call_id="nrc-1"),
    ]
    jump = await RCAFinishMiddleware().abefore_model({"messages": messages}, None)
    assert jump == {"jump_to": "end"}


async def test_exit_middleware_lets_the_model_answer_a_later_message():
    # A correction request after the call means the model must answer again.
    messages = [
        HumanMessage("investigate"),
        AIMessage(content="", tool_calls=[_no_root_cause_call()]),
        ToolMessage("Recorded.", tool_call_id="nrc-1"),
        HumanMessage("Your answer could not be saved"),
    ]
    assert await RCAFinishMiddleware().abefore_model({"messages": messages}, None) is None
    other_turn = [
        HumanMessage("investigate"),
        AIMessage(content="", tool_calls=[{"name": "_other_tool", "args": {}, "id": "t-1"}]),
        ToolMessage("ok", tool_call_id="t-1"),
    ]
    assert await RCAFinishMiddleware().abefore_model({"messages": other_turn}, None) is None


async def test_a_text_answer_is_corrected_once():
    result = await _run_agent(
        AIMessage(content="No root cause found."),
        AIMessage(content=json.dumps(make_found_answer())),
    )
    assert to_rca_report(result, _ctx()).result.type == "root_cause_identified"
    rejected, correction = result["messages"][1], result["messages"][2]
    assert rejected.content == "No root cause found."
    assert isinstance(correction, HumanMessage)
    assert "could not be saved" in correction.content
    assert NO_ROOT_CAUSE_TOOL in correction.content


async def test_a_text_answer_can_be_corrected_with_the_tool():
    result = await _run_agent(
        AIMessage(content="Nothing wrong here."),
        AIMessage(content="", tool_calls=[_no_root_cause_call()]),
    )
    assert to_rca_report(result, _ctx()).result.type == "no_root_cause_identified"


async def test_a_second_text_answer_fails_the_run():
    with pytest.raises(StructuredOutputValidationError):
        await _run_agent(AIMessage(content="No root cause."), AIMessage(content="Still none."))


async def test_with_the_rca_middleware_a_correction_is_logged_as_its_own_call():
    from src.agent.agent import RCA_AGENT
    from src.agent.middleware import LoggingMiddleware

    middleware = [m() for m in RCA_AGENT._middleware_classes]
    logging_mw = next(m for m in middleware if isinstance(m, LoggingMiddleware))
    turns = [AIMessage(content="No root cause found."), AIMessage(json.dumps(make_found_answer()))]
    agent = create_agent(
        model=_FakeModel(messages=iter(turns)),
        tools=[NO_ROOT_CAUSE],
        middleware=middleware,
        response_format=ProviderStrategy(found_report_schema()),
    )
    result = await agent.ainvoke({"messages": [{"role": "user", "content": "investigate"}]})
    assert to_rca_report(result, _ctx()).result.type == "root_cause_identified"
    assert logging_mw.model_call_count == 2
