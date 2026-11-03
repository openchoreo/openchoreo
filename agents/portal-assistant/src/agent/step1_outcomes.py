# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Add exact pass/fail results to a check edit's Step 1 proposals.

In Step 1 of a check_authoring edit the model proposes the new rule as
``**Proposed rule:** `fact` `operator` `value```. gpt-4o-mini's own pass/fail
explanations are often wrong ("must be internal — private passes") and it
keeps offering the current rule as a second choice. ``annotate_proposals``
fixes both in code: it drops proposals identical to the current rule and,
when the fact's possible values are known (booleans, or a description that
lists them), replaces the model's explanation with the computed result.
"""

from __future__ import annotations

import json
import re
from typing import Any

_PROPOSAL_RE = re.compile(
    r"^(?P<prefix>[ \t]*(?:\d+[.)][ \t]*)?)\**Proposed rule:?\**:?[ \t]*(?P<body>.+)$",
    re.MULTILINE,
)
_LEAF_RE = re.compile(r"`([\w.]+)`\s*`(\w+)`\s*`([^`]*)`")
_NUMBERED_RE = re.compile(r"^([ \t]*)\d+([.)])", re.MULTILINE)
_REPLY_RE = re.compile(r"Reply with 1 or 2[^\n]*")
_RULE_FENCE_RE = re.compile(r"```")
_CHECK_RULE_RE = re.compile(r"```(?:json)?\s*([\s\S]*?)```", re.IGNORECASE)

_OPERATORS = {
    "equal": lambda v, x: v == x,
    "notEqual": lambda v, x: v != x,
    "in": lambda v, x: isinstance(x, list) and v in x,
    "notIn": lambda v, x: isinstance(x, list) and v not in x,
}


def _value(raw: str) -> Any:
    try:
        return json.loads(raw)
    except ValueError:
        return raw.strip().strip('"')


def _parse(body: str) -> tuple[str, list[tuple[str, str, Any]]] | None:
    """``(connective, leaves)`` of a proposal, or None if it can't be read."""
    leaves = [(f, op, _value(v)) for f, op, v in _LEAF_RE.findall(body)]
    if not leaves:
        return None
    between = _LEAF_RE.sub("|", body)
    has_and, has_or = " AND " in between, " OR " in between
    if has_and and has_or:
        return None
    return ("any" if has_or else "all"), leaves


def _rule_shape(rule: Any) -> tuple[str, list[tuple[str, str, Any]]] | None:
    """The same ``(connective, leaves)`` shape for a flat saved rule."""
    if isinstance(rule, dict) and set(rule) == {"conditions"}:
        rule = rule["conditions"]
    if not isinstance(rule, dict) or len(rule) != 1:
        return None
    (connective, children), = rule.items()
    if connective not in ("all", "any") or not isinstance(children, list):
        return None
    if not all(isinstance(c, dict) and "fact" in c for c in children):
        return None
    return connective, [(c["fact"], c.get("operator"), c.get("value")) for c in children]


def _same(a: tuple[str, list], b: tuple[str, list]) -> bool:
    norm = lambda shape: (  # noqa: E731
        shape[0] if len(shape[1]) > 1 else "all",
        sorted(json.dumps(leaf, sort_keys=True) for leaf in shape[1]),
    )
    return norm(a) == norm(b)


def _domain(fact: str, scope: dict[str, Any]) -> list[Any] | None:
    """All values ``fact`` can take, when the forwarded fact table says."""
    for retriever in scope.get("available_fact_retrievers") or []:
        for f in retriever.get("facts") or []:
            if f.get("name") != fact:
                continue
            if f.get("type") == "boolean":
                return [True, False]
            listed = (f.get("description") or "").rsplit(":", 1)[-1]
            values = [v.strip(" .") for v in re.split(r",\s*(?:or\s+)?|\s+or\s+", listed)]
            if len(values) >= 2 and all(re.fullmatch(r"[\w-]+", v) for v in values):
                return values
            return None
    return None


def _outcome(shape: tuple[str, list[tuple[str, str, Any]]], scope: dict[str, Any]) -> str | None:
    """e.g. "internal ✅ pass · private ❌ fail · public ❌ fail"."""
    connective, leaves = shape
    facts = {fact for fact, _, _ in leaves}
    if len(facts) != 1 or any(op not in _OPERATORS for _, op, _ in leaves):
        return None
    domain = _domain(facts.pop(), scope)
    if not domain:
        return None
    combine = any if connective == "any" else all
    parts = []
    for value in domain:
        passes = combine(_OPERATORS[op](value, x) for _, op, x in leaves)
        shown = json.dumps(value) if isinstance(value, bool) else value
        parts.append(f"{shown} {'✅ pass' if passes else '❌ fail'}")
    # Passing values first, so "who passes" reads at a glance.
    parts.sort(key=lambda p: "❌" in p)
    return " · ".join(parts)


def annotate_new_check(message: str, scope: dict[str, Any] | None) -> str:
    """Return ``message`` with who passes the drafted rule, under its block.

    A drafted check states its intent ("Fails if the repository is archived")
    and then a rule that has to express the opposite — what passes. The model
    sometimes writes the failing state as the rule (``githubIsArchived equal
    true``); the computed line makes that visible next to the Description.
    Only for a new check whose rule has one fact with known values.
    """
    if not scope or scope.get("case_type") != "check_authoring" or scope.get("check_id"):
        return message
    fence = _CHECK_RULE_RE.search(message)
    if not fence:
        return message
    try:
        shape = _rule_shape(json.loads(fence.group(1)))
    except ValueError:
        return message
    result = _outcome(shape, scope) if shape else None
    if result is None:
        return message
    line = f"\n\n**Who passes:** `{shape[1][0][0]}` — {result}"
    return message[: fence.end()] + line + message[fence.end():]


def annotate_proposals(message: str, scope: dict[str, Any] | None) -> str:
    """Return ``message`` with exact results on its Step 1 proposals.

    Only touches check_authoring edit replies that have ``Proposed rule:``
    lines and no rule block yet; everything else is returned unchanged.
    """
    if not scope or scope.get("case_type") != "check_authoring" or not scope.get("check_id"):
        return message
    if _RULE_FENCE_RE.search(message) or not _PROPOSAL_RE.search(message):
        return message
    try:
        current = _rule_shape(json.loads(scope.get("current_rule") or ""))
    except ValueError:
        current = None

    dropped = 0

    def rewrite(match: re.Match[str]) -> str:
        nonlocal dropped
        shape = _parse(match.group("body"))
        if shape is None:
            return match.group(0)
        if current and _same(shape, current) and match.group("prefix").strip():
            dropped += 1
            return "\0"  # a numbered choice that keeps the current rule
        result = _outcome(shape, scope)
        if result is None:
            return match.group(0)
        notation = match.group("body")[: list(_LEAF_RE.finditer(match.group("body")))[-1].end()]
        return f"{match.group('prefix')}**Proposed rule:** {notation} — {result}"

    out = _PROPOSAL_RE.sub(rewrite, message)
    if dropped:
        out = re.sub(r"^\0\n?", "", out, flags=re.MULTILINE)
        counter = iter(range(1, 100))
        out = _NUMBERED_RE.sub(lambda m: f"{m.group(1)}{next(counter)}{m.group(2)}", out)
        if len(_NUMBERED_RE.findall(out)) == 1:
            out = _REPLY_RE.sub("Reply yes (or describe what you want).", out)
    return out
