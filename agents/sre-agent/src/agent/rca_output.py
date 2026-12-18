# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Turns the RCA agent's answer, the found report or a report_no_root_cause call, into an
RCAReport, adding the alert_context built from the alert."""

import types
from collections.abc import Sequence
from typing import Annotated, Any, Union, get_args, get_origin

from langchain_core.messages import AIMessage, BaseMessage
from langchain_core.tools import StructuredTool
from pydantic import BaseModel, ValidationError

from src.helpers import AlertScope
from src.models.rca_llm_schema import NO_ROOT_CAUSE_TOOL, NoRootCauseIdentifiedReport
from src.models.rca_report import AlertCondition, RCAReport, ReportAlertContext


class InvalidRCAOutput(ValueError):
    """The model's answer can't become a valid RCAReport; the message says why."""


def correction_request(error: object) -> str:
    """The message that asks the model to fix an answer that could not be saved."""
    return (
        f"Your answer could not be saved: {str(error)[:2000]}\n"
        "Correct it: write the report again in the provided response structure, or call "
        f"{NO_ROOT_CAUSE_TOOL} if no root cause was identified."
    )


async def _report_no_root_cause(**_: Any) -> str:
    # The arguments are the report; to_rca_report reads them from the tool call.
    return "Recorded. The investigation is finished."


# return_direct ends the run after the call, so the model is never pushed into the found
# report's schema when it has no root cause to put there.
NO_ROOT_CAUSE = StructuredTool.from_function(
    coroutine=_report_no_root_cause,
    name=NO_ROOT_CAUSE_TOOL,
    description=NoRootCauseIdentifiedReport.__doc__,
    args_schema=NoRootCauseIdentifiedReport,
    return_direct=True,
)

# ---------------------------------------------------------------- alert context


def _to_float(value: Any) -> float:
    try:
        return float(value)
    except TypeError, ValueError:
        return 0.0


def build_alert_context(alert: Any, scope: AlertScope) -> ReportAlertContext:
    """The report's alert_context, from the alert the analysis was started with.

    `alert` is the REST AlertContext model or, for a manual RCA from MCP, a plain dict.
    The observer sends the trigger value as a string; one that is missing or not a number
    becomes 0.0, as the FinOps trigger already does.
    """
    if isinstance(alert, BaseModel):
        alert = alert.model_dump()
    alert = alert or {}
    rule = alert.get("rule") or {}
    source = rule.get("source") or {}
    condition = rule.get("condition")
    return ReportAlertContext(
        alert_id=str(alert.get("id") or ""),
        alert_name=str(rule.get("name") or ""),
        alert_description=rule.get("description"),
        severity=rule.get("severity"),
        triggered_at=str(alert.get("timestamp") or ""),
        trigger_value=_to_float(alert.get("value")),
        source_type=source.get("type"),
        source_query=source.get("query"),
        source_metric=source.get("metric"),
        condition=AlertCondition.model_validate(condition) if condition else None,
        component=scope.component or "",
        release_line=scope.release_line,
        project=scope.project,
        environment=scope.environment,
    )


# ---------------------------------------------------------------- mapping


def _blank_to_none(tp: Any, value: Any) -> Any:
    """Turn "" into None wherever the RCAReport field at this spot allows None."""
    if get_origin(tp) is Annotated:
        return _blank_to_none(get_args(tp)[0], value)
    if get_origin(tp) in (Union, types.UnionType):
        args = get_args(tp)
        if value == "" and type(None) in args:
            return None
        if isinstance(value, dict):  # an optional model, or a discriminated union of models
            for model in (a for a in args if isinstance(a, type) and issubclass(a, BaseModel)):
                discriminator = model.model_fields.get("type")
                if discriminator is None or value.get("type") == discriminator.default:
                    return _blank_to_none(model, value)
        return value
    if get_origin(tp) is list and isinstance(value, list):
        return [_blank_to_none(get_args(tp)[0], item) for item in value]
    if isinstance(tp, type) and issubclass(tp, BaseModel) and isinstance(value, dict):
        return {
            k: _blank_to_none(tp.model_fields[k].annotation, v) if k in tp.model_fields else v
            for k, v in value.items()
        }
    return value


def _no_root_cause_args(messages: Sequence[BaseMessage]) -> dict[str, Any] | None:
    """Arguments of the run's last report_no_root_cause call, if it made one."""
    for message in reversed(messages):
        if isinstance(message, AIMessage):
            for call in reversed(message.tool_calls):
                if call["name"] == NO_ROOT_CAUSE_TOOL:
                    return call["args"]
    return None


def to_rca_report(result: dict[str, Any], alert_context: ReportAlertContext) -> RCAReport:
    """The RCAReport from an RCA agent run's result, or raise InvalidRCAOutput."""
    answer = result.get("structured_response")
    if isinstance(answer, dict):
        report = dict(answer)
    else:
        args = _no_root_cause_args(result.get("messages", []))
        if args is None:
            raise InvalidRCAOutput(
                f"the run ended with neither the report nor a {NO_ROOT_CAUSE_TOOL} call"
            )
        try:
            none = NoRootCauseIdentifiedReport.model_validate(args).model_dump(mode="json")
        except ValidationError as e:
            raise InvalidRCAOutput(f"invalid {NO_ROOT_CAUSE_TOOL} arguments: {e}") from e
        report = {
            "summary": none["summary"],
            "result": {
                "type": "no_root_cause_identified",
                "outcome": none["outcome"],
                "explanation": none["explanation"],
                "recommendations": none["recommendations"],
            },
            "investigation_path": none["investigation_path"],
        }
    # The built object, not a dict: it is already valid, so it is neither changed nor
    # validated again, and an error below can only come from the model's answer.
    report["alert_context"] = alert_context
    try:
        return RCAReport.model_validate(_blank_to_none(RCAReport, report))
    except ValidationError as e:
        raise InvalidRCAOutput(f"the answer is not a valid report: {e}") from e
