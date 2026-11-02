# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Make sure an edited check's reply suggests every text field it affects.

On a check_authoring edit, the model returns the edited rule followed by a
"Suggested related changes" list for the check's Name, Description and
How to pass text. Small models (gpt-4o-mini) often answer "None" even when
those texts still describe the old rule. ``complete_suggestions`` checks
this in code: it diffs the current and edited rules, finds which fields
mention what changed, asks the model to rewrite only the fields it missed,
and rebuilds the list in the exact ``- Field: `old` → `new``` form the
drawer gives copy buttons.
"""

from __future__ import annotations

import asyncio
import json
import logging
import re
from typing import Any

from pydantic import BaseModel, Field

from src.agent.builder import _describe_conditions
from src.clients import get_model

logger = logging.getLogger(__name__)

_RULE_FENCE_RE = re.compile(r"```(?:json)?\s*([\s\S]*?)```", re.IGNORECASE)
_SUGGESTION_RE = re.compile(
    r"^[ \t]*(?:[-*]|\d+[.)])?[ \t]*\**(Name|Description|How to pass|Solution)\**"
    r"(?:[ \t]*\(new\))?\**[ \t]*:[ \t]*\**[ \t]*(.+?)[ \t]*$",
    re.IGNORECASE | re.MULTILINE,
)
_ARROW_RE = re.compile(r"\s+(?:→|->)\s+")

# (label shown to the user, scope key) — "How to pass" is the form's label
# for metadata.solution.
_FIELDS = (("Name", "check_name"), ("Description", "check_description"), ("How to pass", "check_solution"))

# Words in a fact name that say nothing about *what* is checked.
_FACT_STOP_WORDS = {
    "github", "gitlab", "requires", "required", "require", "has", "have",
    "allows", "allow", "is", "are", "count", "days", "since", "number", "of",
}
_REWRITE_TIMEOUT_S = 20


class _Rewrite(BaseModel):
    """Rewritten text for each requested field; leave a field null to keep it."""

    name: str | None = Field(default=None, description="New Name — a short title")
    description: str | None = Field(default=None, description="New Description — one sentence")
    how_to_pass: str | None = Field(default=None, description="New How to pass — how to fix a failing check")


def _unwrap(node: Any) -> Any:
    if isinstance(node, dict) and set(node) == {"conditions"}:
        return node["conditions"]
    return node


def _leaves(node: Any) -> list[tuple[str, str, str]]:
    """``(fact, operator, value-as-JSON)`` for every leaf condition."""
    found: list[tuple[str, str, str]] = []
    if isinstance(node, list):
        for item in node:
            found.extend(_leaves(item))
    elif isinstance(node, dict):
        if "fact" in node:
            found.append((str(node["fact"]), str(node.get("operator")), json.dumps(node.get("value"), sort_keys=True)))
        else:
            for child in node.values():
                found.extend(_leaves(child))
    return found


def _fact_stems(fact: str) -> list[str]:
    """Word stems naming what a fact checks: githubRequiresStatusChecks → statu, check."""
    words = re.findall(r"[A-Z]?[a-z]+|[A-Z]+(?![a-z])", fact)
    return [w.lower()[:5] for w in words if w.lower() not in _FACT_STOP_WORDS and len(w) > 2]


def _mentions_fact(text: str, fact: str) -> bool:
    stems = _fact_stems(fact)
    words = [w.lower() for w in re.findall(r"[A-Za-z]+", text)]
    return bool(stems) and all(any(w.startswith(s) for w in words) for s in stems)


def _mentions_value(text: str, value_json: str) -> bool:
    try:
        value = json.loads(value_json)
    except ValueError:
        return False
    values = value if isinstance(value, list) else [value]
    for v in values:
        if isinstance(v, bool) or not isinstance(v, (str, int, float)):
            continue
        if re.search(rf"(?<![\w.]){re.escape(str(v))}(?![\w.])", text, re.IGNORECASE):
            return True
    return False


def affected_fields(scope: dict[str, Any], old_rule: Any, new_rule: Any) -> list[str]:
    """Labels of the check's text fields that mention a changed condition."""
    old, new = set(_leaves(_unwrap(old_rule))), set(_leaves(_unwrap(new_rule)))
    changed = old ^ new
    if not changed:
        return []
    facts = {fact for fact, _, _ in changed}
    # Every old value of a changed fact: allowing "internal" next to
    # "private" keeps the "private" leaf, yet "Repo must be private" is
    # now wrong.
    old_values = {value for fact, _, value in old if fact in facts}
    affected = []
    for label, key in _FIELDS:
        text = scope.get(key) or ""
        if text and (
            any(_mentions_fact(text, f) for f in facts)
            or any(_mentions_value(text, v) for v in old_values)
        ):
            affected.append(label)
    return affected


def _clean(value: str) -> str:
    return value.strip().strip("`\"*").strip()


def _parse_suggestions(tail: str) -> dict[str, tuple[str | None, str]]:
    """The model's own suggestions after the rule block, keyed by field label."""
    found: dict[str, tuple[str | None, str]] = {}
    for match in _SUGGESTION_RE.finditer(tail):
        label = match.group(1).lower()
        label = "How to pass" if label in ("how to pass", "solution") else label.capitalize()
        parts = _ARROW_RE.split(match.group(2))
        new = _clean(re.sub(r"[`\"*]+[.,;:!]*$", "", parts[-1]))
        if new:
            found[label] = (_clean(parts[0]) if len(parts) > 1 else None, new)
    return found


async def _rewrite(scope: dict[str, Any], labels: list[str], old_rule: Any, new_rule: Any) -> dict[str, str]:
    """One small model call that rewrites only ``labels`` for the new rule."""
    keys = dict(_FIELDS)
    current = "\n".join(f"- {label}: {scope.get(keys[label])}" for label in labels)
    prompt = (
        "A compliance check's rule was edited.\n"
        f"Old rule: {_describe_conditions(_unwrap(old_rule))}\n"
        f"New rule: {_describe_conditions(_unwrap(new_rule))}\n"
        "(The check passes when the rule matches.)\n\n"
        "Rewrite only these fields so they describe the NEW rule. Keep the same style "
        "and length; change only what the edit made wrong. Name is a short title; "
        "Description is one sentence like \"Fails if …\"; How to pass says how to fix "
        "a failing check (the setting to change).\n"
        f"{current}"
    )
    model = get_model().with_structured_output(_Rewrite)
    result: _Rewrite = await asyncio.wait_for(model.ainvoke(prompt), _REWRITE_TIMEOUT_S)
    by_label = {"Name": result.name, "Description": result.description, "How to pass": result.how_to_pass}
    return {label: by_label[label].strip() for label in labels if by_label.get(label)}


def _section(suggestions: dict[str, tuple[str | None, str]]) -> str:
    lines = ["Suggested related changes:"]
    for label, _ in _FIELDS:
        if label not in suggestions:
            continue
        old, new = suggestions[label]
        if old:
            lines.append(f"- {label}: `{old}` → `{new}`")
        else:
            lines.append(f"- {label} (new): `{new}`")
    if len(lines) == 1:
        lines.append("- None — the name, description and How to pass text still match the new rule.")
    return "\n".join(lines)


async def complete_suggestions(message: str, scope: dict[str, Any] | None) -> str:
    """Return ``message`` with a complete "Suggested related changes" list.

    Only acts on check_authoring edit replies that contain an edited rule;
    anything else (new checks, Step 1 questions, other cases) is returned
    unchanged. On any failure the model's own message is kept.
    """
    if not scope or scope.get("case_type") != "check_authoring" or not scope.get("check_id"):
        return message
    fence = _RULE_FENCE_RE.search(message)
    if not fence:
        return message
    try:
        new_rule = json.loads(fence.group(1))
        old_rule = json.loads(scope.get("current_rule") or "")
    except ValueError:
        return message

    suggestions = _parse_suggestions(message[fence.end():])
    keys = dict(_FIELDS)
    # The "current" text is always the saved one — the model sometimes
    # paraphrases it, or invents one for an empty field.
    for label, (_, new) in list(suggestions.items()):
        suggestions[label] = (scope.get(keys[label]) or None, new)
    missing = [label for label in affected_fields(scope, old_rule, new_rule) if label not in suggestions]
    if missing:
        logger.info("Edit reply missed suggestions for %s — asking for them", ", ".join(missing))
        try:
            rewritten = await _rewrite(scope, missing, old_rule, new_rule)
        except Exception as exc:  # noqa: BLE001 — keep the model's reply on any failure
            logger.warning("Suggestion rewrite failed (%s); keeping the model's reply", exc)
            rewritten = {}
        for label, new in rewritten.items():
            suggestions[label] = (scope.get(keys[label]), new)

    # Drop "changes" that leave the text as it was.
    suggestions = {k: v for k, v in suggestions.items() if v[1] != (v[0] or "")}
    return f"{message[:fence.end()].rstrip()}\n\n{_section(suggestions)}"
