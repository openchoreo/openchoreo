# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""A2UI surfaces the drawer renders under a reply.

Built by code, not the model, in the A2UI v1.0 message format
(https://a2ui.org/concepts/messages/). A button's ``userMessage`` is sent
as the user's next chat message, so the usual approval check still
decides what happens next — the buttons add no new way to approve.
"""

from __future__ import annotations

import uuid
from typing import Any

A2UI_VERSION = "1.0"
# The drawer's own catalog: the basic Row / Text / Button APIs, drawn with
# the portal's components. A2UI's processor needs a catalog on the surface
# even though the spec marks ``catalogId`` optional.
CATALOG_ID = "openchoreo.dev:portal-assistant/v1"


def _button(
    button_id: str, label: str, action: str, user_message: str, *, primary: bool = False,
) -> list[dict[str, Any]]:
    """A Button and its Text label, as two components."""
    button: dict[str, Any] = {
        "id": button_id,
        "component": "Button",
        "child": f"{button_id}_label",
        "action": {"event": {"name": action, "userMessage": user_message}},
    }
    if primary:
        button["variant"] = "primary"
    return [button, {"id": f"{button_id}_label", "component": "Text", "text": label}]


def edit_question_surface(choices: list[int]) -> dict[str, Any]:
    """The answer buttons for an edit's confirmation question.

    One proposal (``choices`` empty or a single number) gets Yes / No;
    numbered choices get one button per choice, sending its number, plus
    No — "yes" alone doesn't say which choice.
    """
    if len(choices) > 1:
        buttons = [
            component
            for i, n in enumerate(choices)
            for component in _button(
                f"choice_{n}", f"Use choice {n}", "pick_choice", str(n), primary=i == 0,
            )
        ]
    else:
        buttons = _button("yes", "Yes, change it", "confirm_edit", "yes", primary=True)
    buttons += _button("no", "No", "reject_edit", "no")
    button_ids = [c["id"] for c in buttons if c["component"] == "Button"]
    return {
        "version": A2UI_VERSION,
        "createSurface": {
            "surfaceId": f"edit-question-{uuid.uuid4().hex[:12]}",
            "catalogId": CATALOG_ID,
            "components": [
                {"id": "root", "component": "Row", "children": button_ids},
                *buttons,
            ],
        },
    }
