# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""The confirm card for a check_authoring reply.

The reply holds everything a save needs. For an edit's Step 2: the edited
rule and the suggested Name / Description / How to pass. For a new check:
Name, Description, the retriever, category and tier, and the rule.
``build_confirmation`` reads them from the final message — code, not the
model, decides what the card offers — validates the rule through Backstage
as the signed-in user, and signs the change so the confirm endpoint saves
exactly what the card showed.

Any failure means no card: the reply still arrives, and the user can copy
the rule into the form as before.
"""

from __future__ import annotations

import json
import logging
import re
from typing import Any

from common.auth.bearer import BearerTokenAuth
from src.agent.edit_suggestions import _RULE_FENCE_RE, _clean, _parse_suggestions, _unwrap
from src.agent.number_guard import rule_numbers, text_mismatches
from src.agent.pending_actions import sign
from src.clients.mcp import backstage_tools_as_user, call_backstage_tool

logger = logging.getLogger(__name__)

# Suggestion label → (action / event field name).
_TEXT_FIELDS = {"Name": "name", "Description": "description", "How to pass": "how_to_pass"}

# The labelled lines before the rule in a new-check reply.
_HEAD_RE = re.compile(
    r"^[ \t]*\**(Name|Description|(?:Suggested )?Fact Retriever|Suggested Category"
    r"|Suggested Maturity Tier)\**[ \t]*:[ \t]*\**[ \t]*(.+?)[ \t]*$",
    re.IGNORECASE | re.MULTILINE,
)
# Tier names → metadata.rank, as in the scorecards plugin's TIER_LABEL.
_TIER_RANK = {"bronze": 1, "silver": 2, "gold": 3}

# A short request to save what was just drafted, and nothing else: "save
# this", "publish it", "yes, save and publish". Anything longer ("save it but
# rename it to …") goes to the model.
_SAVE_REQUEST_RE = re.compile(
    r"(?:(?:yes|ok|okay|sure|great|perfect|looks good)[,.!]?\s+)?(?:please\s+)?"
    r"(?:go ahead and\s+)?(?:save|apply|publish|unpublish|update)"
    r"(?:\s+(?:it|this|that|the (?:check|change|changes|rule|edit)))?"
    r"(?:\s+(?:as (?:a )?draft|and publish(?: it)?|now|please))*[.!]*",
    re.IGNORECASE,
)

SAVE_REQUEST_REPLY = "Here's the change, ready to save — pick an option on the card below."


def rule_fix_note(problems: list[str]) -> str:
    """Asks the model to fix the problems the validator found in its rule."""
    return "\n".join([
        "[Automatic check — not written by the user] validate_check found problems in the "
        "rule you wrote:",
        *(f"- {problem}" for problem in problems),
        "Fix exactly those conditions — keep the rule's meaning — and write your reply "
        "again in the same format.",
    ])


def _edited_rule(message: str) -> Any | None:
    """The conditions of the edited rule in the reply, or None."""
    fence = _RULE_FENCE_RE.search(message)
    if not fence:
        return None
    try:
        rule = _unwrap(json.loads(fence.group(1)))
    except ValueError:
        return None
    if not isinstance(rule, dict) or not {"all", "any", "not"} & set(rule):
        return None
    return rule


def _text_changes(message: str, scope: dict[str, Any]) -> list[dict[str, Any]]:
    """The suggested text changes after the rule, with the saved text as old."""
    fence = _RULE_FENCE_RE.search(message)
    suggestions = _parse_suggestions(message[fence.end():]) if fence else {}
    saved = {
        "name": scope.get("check_name"),
        "description": scope.get("check_description"),
        "how_to_pass": scope.get("check_solution"),
    }
    changes = []
    for label, field in _TEXT_FIELDS.items():
        if label not in suggestions:
            continue
        new = suggestions[label][1]
        if new != (saved[field] or ""):
            changes.append({"field": field, "label": label, "old": saved[field] or None, "new": new})
    return changes


def _new_check_fields(message: str, scope: dict[str, Any]) -> dict[str, Any] | None:
    """Name, description, retriever, category and tier of a drafted check."""
    fence = _RULE_FENCE_RE.search(message)
    head = message[: fence.start()] if fence else message
    lines = {m.group(1).lower(): _clean(m.group(2)) for m in _HEAD_RE.finditer(head)}
    name = lines.get("name")
    retriever = lines.get("fact retriever") or lines.get("suggested fact retriever")
    if not retriever or retriever.lower().startswith("no relevant"):
        selected = scope.get("selected_fact_ids") or []
        retriever = selected[0] if selected else None
    if not name or not retriever:
        return None
    tier = (lines.get("suggested maturity tier") or "").capitalize()
    return {
        "name": name,
        "description": lines.get("description") or "",
        "fact_ids": [retriever],
        "category": lines.get("suggested category") or None,
        "tier": tier if tier.lower() in _TIER_RANK else None,
    }


async def build_confirmation(
    message: str,
    scope: dict[str, Any] | None,
    *,
    user_sub: str,
    backstage_token: str | None,
) -> dict[str, Any] | None:
    """A ``confirmation_required`` event for the reply, or None.

    Only in check_authoring, with the user's Backstage token and a rule in
    the reply: an edit's Step 2, or a drafted new check.
    """
    if not scope or scope.get("case_type") != "check_authoring":
        return None
    if not backstage_token or not user_sub:
        return None
    rule = _edited_rule(message)
    if rule is None:
        return None
    if scope.get("check_id"):
        return await _edit_card(message, scope, rule, user_sub, backstage_token)
    return await _new_check_card(message, scope, rule, user_sub, backstage_token)


async def card_for_save_request(
    messages: list[dict[str, str]],
    scope: dict[str, Any] | None,
    *,
    user_sub: str,
    backstage_token: str | None,
) -> dict[str, Any] | None:
    """The confirm card again when the user just asks to save, or None.

    Built from the previous assistant reply (the drafted check or edited
    rule the user is answering), so "save this" gets the card without a
    model call. None when the latest turn says more than that, or the
    previous reply has no rule.
    """
    if not messages or messages[-1].get("role") != "user":
        return None
    if not _SAVE_REQUEST_RE.fullmatch((messages[-1].get("content") or "").strip()):
        return None
    previous = next((m for m in reversed(messages[:-1]) if m.get("role") == "assistant"), None)
    if previous is None:
        return None
    return await build_confirmation(
        previous.get("content") or "", scope, user_sub=user_sub, backstage_token=backstage_token,
    )


async def _new_check_card(
    message: str,
    scope: dict[str, Any],
    rule: Any,
    user_sub: str,
    backstage_token: str,
) -> dict[str, Any] | None:
    fields = _new_check_fields(message, scope)
    if fields is None:
        logger.info("No confirm card for the new check: no name or fact retriever in the reply")
        return None
    conditions = json.dumps(rule, separators=(",", ":"))
    try:
        tools = await backstage_tools_as_user(BearerTokenAuth(backstage_token))
        validation = await call_backstage_tool(
            tools,
            "validate_check",
            {"factIds": fields["fact_ids"], "rule": {"conditions": conditions}},
        )
    except Exception as exc:  # noqa: BLE001 — no card; the reply still arrives
        logger.warning("No confirm card for the new check: %s", exc)
        return None

    metadata: dict[str, Any] = {}
    if fields["category"]:
        metadata["category"] = fields["category"]
    if fields["tier"]:
        metadata["rank"] = _TIER_RANK[fields["tier"].lower()]
    action = {
        "kind": "create",
        # create_check's input; category and tier go to the check's metadata.
        "check": {
            "name": fields["name"],
            "description": fields["description"],
            "factIds": fields["fact_ids"],
            "rule": {"conditions": conditions},
        },
        "metadata": metadata,
    }
    logger.info("Confirm card for a new check: valid=%s", validation["valid"])
    return {
        "type": "confirmation_required",
        "token": sign(action, user_sub),
        "kind": "create",
        "check_name": fields["name"],
        "description": fields["description"],
        "fact_ids": fields["fact_ids"],
        "category": fields["category"],
        "tier": fields["tier"],
        "new_rule": json.dumps(rule, indent=2),
        "valid": validation["valid"],
        "problems": validation["problems"],
        "warnings": text_mismatches(
            rule_numbers(rule),
            [("Name", fields["name"]), ("Description", fields["description"])],
        ),
    }


def _edit_warnings(
    rule: Any, scope: dict[str, Any], saved: dict[str, Any], text_changes: list[dict[str, Any]],
) -> list[str]:
    """The new rule vs each text as it will read after saving the card."""
    suggested = {change["field"]: change["new"] for change in text_changes}
    current = {
        "name": saved["name"],
        "description": saved.get("description") or scope.get("check_description"),
        "how_to_pass": scope.get("check_solution"),
    }
    texts = [
        (f"suggested {label}", suggested[field]) if field in suggested else (label, current[field])
        for label, field in _TEXT_FIELDS.items()
    ]
    return text_mismatches(rule_numbers(rule), texts)


async def _edit_card(
    message: str,
    scope: dict[str, Any],
    rule: Any,
    user_sub: str,
    backstage_token: str,
) -> dict[str, Any] | None:
    check_id = scope["check_id"]
    try:
        tools = await backstage_tools_as_user(BearerTokenAuth(backstage_token))
        saved = (await call_backstage_tool(tools, "get_check", {"id": check_id}))["check"]
        conditions = json.dumps(rule, separators=(",", ":"))
        validation = await call_backstage_tool(
            tools,
            "validate_check",
            {"factIds": saved["factIds"], "rule": {"conditions": conditions}},
        )
    except Exception as exc:  # noqa: BLE001 — no card; the reply still arrives
        logger.warning("No confirm card for check %s: %s", check_id, exc)
        return None

    text_changes = _text_changes(message, scope)
    action = {
        "kind": "update",
        "check_id": check_id,
        "status": saved["status"],
        # update_check's input as saved, with only the rule changed; the
        # user chooses on the card whether the texts below are applied.
        "check": {
            "name": saved["name"],
            "description": saved.get("description") or "",
            "factIds": saved["factIds"],
            "rule": {"conditions": conditions},
        },
        "texts": {change["field"]: change["new"] for change in text_changes},
    }
    logger.info(
        "Confirm card for check %s: valid=%s, %d text change(s)",
        check_id, validation["valid"], len(text_changes),
    )
    return {
        "type": "confirmation_required",
        "token": sign(action, user_sub),
        "kind": "update",
        "check_id": check_id,
        "check_name": saved["name"],
        "status": saved["status"],
        "current_rule": json.dumps(_unwrap(saved["rule"]), indent=2),
        "new_rule": json.dumps(rule, indent=2),
        "text_changes": text_changes,
        "valid": validation["valid"],
        "problems": validation["problems"],
        "warnings": _edit_warnings(rule, scope, saved, text_changes),
    }
