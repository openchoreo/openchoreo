# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""The confirm card for a check_authoring edit.

After Step 2 the reply holds everything a save needs: the edited rule and
the suggested Name / Description / How to pass. ``build_confirmation``
reads them from the final message — code, not the model, decides what the
card offers — reads the saved check and validates the new rule through
Backstage as the signed-in user, and signs the change so the confirm
endpoint saves exactly what the card showed.

Any failure means no card: the reply still arrives, and the user can copy
the rule into the form as before.
"""

from __future__ import annotations

import json
import logging
from typing import Any

from common.auth.bearer import BearerTokenAuth
from src.agent.edit_suggestions import _RULE_FENCE_RE, _parse_suggestions, _unwrap
from src.agent.pending_actions import sign
from src.clients.mcp import backstage_tools_as_user, call_backstage_tool

logger = logging.getLogger(__name__)

# Suggestion label → (action / event field name).
_TEXT_FIELDS = {"Name": "name", "Description": "description", "How to pass": "how_to_pass"}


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


async def build_confirmation(
    message: str,
    scope: dict[str, Any] | None,
    *,
    user_sub: str,
    backstage_token: str | None,
) -> dict[str, Any] | None:
    """A ``confirmation_required`` event for an edit's Step 2 reply, or None.

    Only for check_authoring edits with the user's Backstage token and an
    edited rule in the reply.
    """
    if not scope or scope.get("case_type") != "check_authoring":
        return None
    check_id = scope.get("check_id")
    if not check_id or not backstage_token or not user_sub:
        return None
    rule = _edited_rule(message)
    if rule is None:
        return None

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
    }
