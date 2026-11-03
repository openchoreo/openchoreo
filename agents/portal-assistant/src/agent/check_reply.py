# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Read the parts of a check_authoring reply that the confirm card needs.

The model writes the rule as a fenced JSON block, followed for an edit by a
"Suggested related changes" list for the check's Name, Description and How
to pass text.
"""

from __future__ import annotations

import re
from typing import Any

RULE_FENCE_RE = re.compile(r"```(?:json)?\s*([\s\S]*?)```", re.IGNORECASE)
_SUGGESTION_RE = re.compile(
    r"^[ \t]*(?:[-*]|\d+[.)])?[ \t]*\**(Name|Description|How to pass|Solution)\**"
    r"(?:[ \t]*\(new\))?\**[ \t]*:[ \t]*\**[ \t]*(.+?)[ \t]*$",
    re.IGNORECASE | re.MULTILINE,
)
_ARROW_RE = re.compile(r"\s+(?:→|->)\s+")


def unwrap(node: Any) -> Any:
    """The conditions of ``{"conditions": ...}``; anything else as is."""
    if isinstance(node, dict) and set(node) == {"conditions"}:
        return node["conditions"]
    return node


def clean(value: str) -> str:
    return value.strip().strip("`\"*").strip()


def parse_suggestions(tail: str) -> dict[str, tuple[str | None, str]]:
    """The model's suggestions after the rule block, keyed by field label."""
    found: dict[str, tuple[str | None, str]] = {}
    for match in _SUGGESTION_RE.finditer(tail):
        label = match.group(1).lower()
        label = "How to pass" if label in ("how to pass", "solution") else label.capitalize()
        parts = _ARROW_RE.split(match.group(2))
        new = clean(re.sub(r"[`\"*]+[.,;:!]*$", "", parts[-1]))
        if new:
            found[label] = (clean(parts[0]) if len(parts) > 1 else None, new)
    return found
