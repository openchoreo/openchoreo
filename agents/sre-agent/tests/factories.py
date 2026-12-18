# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Builders for valid domain objects used across tests."""

from typing import Any

from src.models import RCAReport, RemediationResult
from src.models.rca_report import (
    AlertCondition,
    Finding,
    InvestigationStep,
    LogEvidence,
    LogLevel,
    LogLine,
    Recommendations,
    ReportAlertContext,
    RootCause,
    RootCauseIdentified,
    TimelineEvent,
    TimeRange,
)
from src.models.remediation_result import (
    ActionStatus,
    FieldChange,
    RemediationAction,
    ResourceChange,
)


def make_alert_condition(**overrides: Any) -> AlertCondition:
    defaults: dict[str, Any] = {
        "window": "5m",
        "interval": "1m",
        "operator": ">",
        "threshold": 90,
    }
    defaults.update(overrides)
    return AlertCondition(**defaults)


def make_alert_context(**overrides: Any) -> ReportAlertContext:
    defaults: dict[str, Any] = {
        "alert_id": "alert-1",
        "alert_name": "High CPU",
        "triggered_at": "2026-06-16T00:00:00+00:00",
        "trigger_value": 95.0,
        "condition": make_alert_condition(),
        "component": "my-service",
        "project": "my-project",
        "environment": "development",
    }
    defaults.update(overrides)
    return ReportAlertContext(**defaults)


def make_finding(**overrides: Any) -> Finding:
    defaults: dict[str, Any] = {
        "observation": "Repeated OOM kills",
        "component": "my-service",
        "time_range": TimeRange(
            start="2026-06-16T00:00:00+00:00",
            end="2026-06-16T00:05:00+00:00",
        ),
        "evidence": LogEvidence(
            log_lines=[
                LogLine(
                    timestamp="2026-06-16T00:01:00+00:00",
                    level=LogLevel.ERROR,
                    log="OOMKilled",
                )
            ]
        ),
    }
    defaults.update(overrides)
    return Finding(**defaults)


def make_root_cause(**overrides: Any) -> RootCause:
    defaults: dict[str, Any] = {
        "summary": "Memory limit too low",
        "confidence": "high",
        "analysis": "Usage consistently exceeds the configured limit.",
        "supporting_findings": [make_finding()],
    }
    defaults.update(overrides)
    return RootCause(**defaults)


def make_root_cause_identified(**overrides: Any) -> RootCauseIdentified:
    defaults: dict[str, Any] = {
        "root_causes": [make_root_cause()],
        "timeline": [TimelineEvent(timestamp="2026-06-16T00:00:00+00:00", event="Alert fired")],
        "recommendations": Recommendations(),
    }
    defaults.update(overrides)
    return RootCauseIdentified(**defaults)


def make_rca_report(**overrides: Any) -> RCAReport:
    defaults: dict[str, Any] = {
        "alert_context": make_alert_context(),
        "summary": "Service was OOM-killed due to an undersized memory limit.",
        "result": make_root_cause_identified(),
        "investigation_path": [
            InvestigationStep(action="Queried logs", outcome="Found OOM kills"),
        ],
    }
    defaults.update(overrides)
    return RCAReport(**defaults)


def make_field_change(**overrides: Any) -> FieldChange:
    defaults: dict[str, Any] = {
        "json_pointer": "/spec/componentTypeEnvironmentConfigs/memoryLimit",
        "value": "512Mi",
    }
    defaults.update(overrides)
    return FieldChange(**defaults)


def make_remediation_action(**overrides: Any) -> RemediationAction:
    defaults: dict[str, Any] = {
        "description": "Raise the memory limit to 512Mi",
        "rationale": "Usage peaks above the current limit.",
        "status": ActionStatus.REVISED,
        "change": ResourceChange(
            release_binding="my-service-development",
            fields=[make_field_change()],
        ),
    }
    defaults.update(overrides)
    return RemediationAction(**defaults)


def make_remediation_result(**overrides: Any) -> RemediationResult:
    defaults: dict[str, Any] = {
        "recommended_actions": [make_remediation_action()],
    }
    defaults.update(overrides)
    return RemediationResult(**defaults)


def make_alert(**overrides: Any) -> dict[str, Any]:
    """An alert as run_analysis receives it (the REST AlertContext, dumped)."""
    defaults: dict[str, Any] = {
        "id": "alert-1",
        "value": "95.5",
        "timestamp": "2026-06-16T00:00:00Z",
        "rule": {
            "name": "High CPU",
            "description": "CPU above 90%",
            "severity": "critical",
            "source": {"type": "metric", "query": None, "metric": "cpu_usage"},
            "condition": {"window": "5m", "interval": "1m", "operator": ">", "threshold": 90},
        },
    }
    defaults.update(overrides)
    return defaults


def make_found_answer(**overrides: Any) -> dict[str, Any]:
    """The found report as the model returns it (rca_llm_schema.RootCauseIdentifiedReport):
    every property present, "" where RCAReport allows None."""
    window = {"start": "2026-06-16T00:00:00Z", "end": "2026-06-16T00:05:00Z"}
    defaults: dict[str, Any] = {
        "summary": "Service was OOM-killed due to an undersized memory limit.",
        "result": {
            "type": "root_cause_identified",
            "root_causes": [
                {
                    "summary": "Memory limit too low",
                    "confidence": "high",
                    "analysis": "Usage consistently exceeds the configured limit.",
                    "supporting_findings": [
                        {
                            "observation": "Repeated OOM kills",
                            "component": "my-service",
                            "time_range": window,
                            "evidence": {
                                "type": "log",
                                "log_lines": [
                                    {
                                        "timestamp": "2026-06-16T00:01:00Z",
                                        "level": "ERROR",
                                        "log": "OOMKilled",
                                    }
                                ],
                                "repetition": "Repeated 12 times in 5 minutes",
                            },
                        },
                        {
                            "observation": "Memory at the limit",
                            "component": "my-service",
                            "time_range": window,
                            "evidence": {"type": "metric", "summary": "Memory peaked at `99%`"},
                        },
                        {
                            "observation": "Slow queries",
                            "component": "my-service",
                            "time_range": window,
                            "evidence": {
                                "type": "trace",
                                "trace_id": "4bf92f3577b34da6",
                                "span_id": "",
                                "summary": "db.query took `4,800ms`",
                                "is_error": False,
                                "error_message": "",
                                "repetition": "",
                            },
                        },
                    ],
                }
            ],
            "timeline": [
                {"timestamp": "2026-06-16T00:00:00Z", "component": "", "event": "Alert fired"}
            ],
            "excluded_causes": [],
            "recommendations": {"recommended_actions": [], "observability_recommendations": []},
        },
        "investigation_path": [
            {"action": "Queried logs", "outcome": "Found OOM kills", "rationale": ""}
        ],
    }
    defaults.update(overrides)
    return defaults


def make_no_root_cause_args(**overrides: Any) -> dict[str, Any]:
    """Arguments of a report_no_root_cause call (rca_llm_schema.NoRootCauseIdentifiedReport)."""
    defaults: dict[str, Any] = {
        "summary": "A single latency spike that recovered within a minute.",
        "outcome": "transient",
        "explanation": "One 1-minute sample reached 1.2s, then latency returned to normal.",
        "investigation_path": [
            {"action": "Queried metrics", "outcome": "One short spike", "rationale": None}
        ],
    }
    defaults.update(overrides)
    return defaults


def make_rca_run(
    answer: dict[str, Any] | None = None, no_root_cause: dict[str, Any] | None = None
) -> dict[str, Any]:
    """An RCA agent run's result: ended with the found report, or with a report_no_root_cause
    call (pass no_root_cause), or with neither (pass nothing)."""
    from langchain_core.messages import AIMessage, HumanMessage, ToolMessage

    messages: list[Any] = [HumanMessage(content="Investigate the alert")]
    if no_root_cause is not None:
        messages += [
            AIMessage(
                content="",
                tool_calls=[{"name": "report_no_root_cause", "args": no_root_cause, "id": "c1"}],
            ),
            ToolMessage(content="Recorded.", name="report_no_root_cause", tool_call_id="c1"),
        ]
        return {"messages": messages}
    if answer is not None:
        messages.append(AIMessage(content=""))
        return {"messages": messages, "structured_response": answer}
    messages.append(AIMessage(content="Done."))
    return {"messages": messages}
