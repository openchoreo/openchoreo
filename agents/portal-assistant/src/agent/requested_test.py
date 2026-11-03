# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Run the test the user asked for when the model didn't.

"Change it to 60 days and test it on order-api" first gets the Step 1
question; the dry-run belongs to Step 2, after the user's "1" or "yes".
By then gpt-4o-mini often writes the edited rule without testing it, and
the user has to ask again. ``add_requested_test`` runs ``dry_run_check``
itself — on the rule the confirm card shows, as the signed-in user — and
adds the "Tested on" summary the prompt asks for. Code, not the model,
decides that the test runs.
"""

from __future__ import annotations

import json
import logging
import re
from typing import Any

from common.auth.bearer import BearerTokenAuth
from src.clients.mcp import backstage_tools_as_user, call_backstage_tool

logger = logging.getLogger(__name__)

# "test it on order-api", "dry-run this on `component:default/order-api`".
# A bare "run on" is left out: "status checks must run on pull requests".
_THE_CHECK = r"(?:it|this|that|the (?:check|rule|change))"
_TEST_ON_RE = re.compile(
    rf"\b(?:(?:test|try|dry[\s-]?run)(?:\s+{_THE_CHECK})?|run\s+{_THE_CHECK})"
    r"\s+(?:on|against)\s+(?:the\s+)?(?:component\s+)?`?([\w-]+(?::[\w-]+(?:/[\w.-]+)?)?)`?",
    re.IGNORECASE,
)
# The orchestrator's stamp of the edited check (see _stamp_check_context).
_CHECK_CONTEXT_RE = re.compile(r"<check-context>[\s\S]*?</check-context>")
_TESTED_RE = re.compile(r"\bTested on\b")


def _entity_ref(name: str) -> str:
    """``kind:namespace/name``, defaulting to a component in default."""
    if ":" not in name:
        return f"component:default/{name}"
    kind, rest = name.split(":", 1)
    return f"{kind}:{rest}" if "/" in rest else f"{kind}:default/{rest}"


def requested_entity(
    message: str, messages: list[dict[str, str]], confirmation: dict[str, Any] | None,
) -> str | None:
    """The entity to test the card's rule on, or None.

    Only when the reply has a confirm card with a valid rule that the model
    didn't already test, and the user named an entity in the latest turn or
    the one it answers: the request names it, the "yes" after Step 1 doesn't.
    """
    if not confirmation or not confirmation.get("valid") or _TESTED_RE.search(message):
        return None
    user_turns = [m.get("content") or "" for m in messages if m.get("role") == "user"]
    for text in reversed(user_turns[-2:]):
        match = _TEST_ON_RE.search(_CHECK_CONTEXT_RE.sub("", text))
        if match:
            return _entity_ref(match.group(1))
    return None


def _summary(entity_ref: str, result: dict[str, Any] | None, error: str | None) -> str:
    """The "Tested on" summary in the prompt's Step 2 format."""
    lines = [f"**Tested on** `{entity_ref}`"]
    if error is not None:
        lines.append(f"- Dry-run result: could not run — {error}")
        return "\n".join(lines)
    for fact, value in (result.get("factValues") or {}).items():
        lines.append(f"- Actual facts: `{fact}` = `{json.dumps(value)}`")
    status = result.get("status")
    if status == "passed":
        outcome = "**Passed** — it meets the edited rule."
    elif status == "failed":
        outcome = "**Failed** — it does not meet the edited rule."
    else:
        reasons = " ".join(r.get("message", "") for r in result.get("reasons") or [])
        outcome = f"**Not applicable** — {reasons or 'the rule does not apply to it.'}"
    lines.append(f"- Dry-run result: {outcome}")
    return "\n".join(lines)


async def add_requested_test(
    message: str,
    entity_ref: str,
    confirmation: dict[str, Any],
    *,
    backstage_token: str,
) -> str:
    """``message`` with the "Tested on" summary of the card's rule on ``entity_ref``.

    A failing dry-run still adds the summary, with the error, so the user
    knows it was tried.
    """
    check = {
        "name": confirmation.get("check_name") or "",
        "description": confirmation.get("description") or "",
        "factIds": confirmation.get("fact_ids") or [],
        "rule": {"conditions": json.dumps(json.loads(confirmation["new_rule"]), separators=(",", ":"))},
    }
    result, error = None, None
    try:
        tools = await backstage_tools_as_user(BearerTokenAuth(backstage_token))
        result = await call_backstage_tool(
            tools, "dry_run_check", {"entityRef": entity_ref, "check": check},
        )
    except Exception as exc:  # noqa: BLE001 — the summary says it failed
        logger.warning("Requested dry-run on %s failed: %s", entity_ref, exc)
        error = str(exc) or "the dry-run failed"
    logger.info("Ran the requested dry-run on %s in code", entity_ref)
    return f"{_summary(entity_ref, result, error)}\n\n{message}"
