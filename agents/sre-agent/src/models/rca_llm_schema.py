# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""What the RCA agent asks the model for, built from the RCAReport classes.

Anthropic can't compile RCAReport's union inside a union into a grammar, so the structured
output is only the found branch (RootCauseIdentifiedReport) and "no root cause" is the
report_no_root_cause tool (NoRootCauseIdentifiedReport). Every rule of RCAReport is kept; only
what providers reject is rewritten: oneOf -> anyOf, all properties required ("" for None),
and for OpenAI strict mode closed objects with $refs inlined.
"""

import copy
from functools import cache
from typing import Any

from pydantic import BaseModel, ConfigDict, Field

from src.models import rca_report as report

NO_ROOT_CAUSE_TOOL = "report_no_root_cause"


def _desc(model: type[BaseModel], field: str) -> str:
    return model.model_fields[field].description or ""


class RootCauseIdentifiedReport(BaseModel):
    """Complete Root Cause Analysis Report OpenChoreo incidents"""

    model_config = ConfigDict(title="RCAReport")

    summary: str = Field(..., description=_desc(report.RCAReport, "summary"))
    result: report.RootCauseIdentified = Field(
        ...,
        description="The root causes identified. If none could be identified, do not write "
        f"this report: call {NO_ROOT_CAUSE_TOOL} instead",
    )
    investigation_path: list[report.InvestigationStep] = Field(
        ..., min_length=1, description=_desc(report.RCAReport, "investigation_path")
    )


class NoRootCauseIdentifiedReport(BaseModel):
    """Report that no root cause could be identified. Call this instead of writing the RCA
    report, only after the investigation is complete; it ends the investigation."""

    summary: str = Field(..., description=_desc(report.RCAReport, "summary"))
    outcome: report.NoRootCauseOutcome = Field(
        ..., description=_desc(report.NoRootCauseIdentified, "outcome")
    )
    explanation: str = Field(..., description=_desc(report.NoRootCauseIdentified, "explanation"))
    recommendations: report.Recommendations | None = Field(
        None, description=_desc(report.NoRootCauseIdentified, "recommendations")
    )
    investigation_path: list[report.InvestigationStep] = Field(
        ..., min_length=1, description=_desc(report.RCAReport, "investigation_path")
    )


def _walk(node: Any, visit) -> None:
    if isinstance(node, dict):
        visit(node)
        for value in list(node.values()):
            _walk(value, visit)
    elif isinstance(node, list):
        for value in node:
            _walk(value, visit)


def _any_of(schema: dict[str, Any]) -> dict[str, Any]:
    """oneOf + discriminator -> anyOf, which both providers accept."""
    s = copy.deepcopy(schema)

    def visit(n: dict[str, Any]) -> None:
        if "oneOf" in n:
            n["anyOf"] = n.pop("oneOf")
        n.pop("discriminator", None)

    _walk(s, visit)
    return s


def _all_required(schema: dict[str, Any]) -> dict[str, Any]:
    """Every property required; `str | None` becomes `str`, with "" for not applicable."""
    s = copy.deepcopy(schema)

    def visit(n: dict[str, Any]) -> None:
        if "anyOf" in n:
            alts = [a for a in n["anyOf"] if a.get("type") != "null"]
            if len(alts) == 1 < len(n["anyOf"]) and alts[0].get("type") == "string":
                del n["anyOf"]
                n.pop("default", None)
                n.update(alts[0])
                n["description"] = (n.get("description", "") + ' Use "" if not applicable.').strip()
        if "properties" in n:
            n["required"] = list(n["properties"])

    _walk(s, visit)
    return s


def _strict(schema: dict[str, Any]) -> dict[str, Any]:
    """OpenAI strict mode: closed objects, no defaults, no keywords next to a $ref.

    A $ref with a sibling description is inlined, as the openai SDK's to_strict_json_schema does.
    """
    s = copy.deepcopy(schema)
    defs = s.get("$defs", {})

    def visit(n: dict[str, Any]) -> None:
        if "$ref" in n and len(n) > 1:
            target = copy.deepcopy(defs[n.pop("$ref").split("/")[-1]])
            n.update({**target, **n})
        n.pop("default", None)
        if n.get("type") == "object" or "properties" in n:
            n["additionalProperties"] = False
            n["required"] = list(n.get("properties", {}))

    _walk(s, visit)
    return s


@cache
def _schema(strict: bool) -> dict[str, Any]:
    schema = _all_required(_any_of(RootCauseIdentifiedReport.model_json_schema()))
    return _strict(schema) if strict else schema


def found_report_schema(*, strict: bool = False) -> dict[str, Any]:
    """The JSON schema of the found report. Pass strict=True for OpenAI strict mode."""
    return copy.deepcopy(_schema(strict))
