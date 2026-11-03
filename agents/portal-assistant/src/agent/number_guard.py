# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Catch numbers that don't add up in a check_authoring edit.

The validator checks a rule's shape, facts and operators — not whether its
numbers mean what the user and the check's text say. Two cases slip through:

- The saved check is already inconsistent: the rule uses 2 but the name,
  description or How to pass say 3. The model then trusts the text and
  describes the rule wrongly. ``saved_mismatches`` finds these; the
  orchestrator tells the model (check context) and the user (Step 1).
- The Step 1 proposal uses a number the user didn't ask for ("require two
  approvals" → ``≥ 1``). ``annotate_step1_numbers`` adds a warning to the
  reply, before the user confirms.

Code, not the model, finds them; nothing is blocked — the user decides.
"""

from __future__ import annotations

import json
import re
from typing import Any

from src.agent.step1_outcomes import _PROPOSAL_RE, _RULE_FENCE_RE, _parse

_NUMBER_WORDS = {
    "zero": 0, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5,
    "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10,
}
_NUMBER_RE = re.compile(
    r"\b(\d+(?:\.\d+)?|" + "|".join(_NUMBER_WORDS) + r")\b", re.IGNORECASE,
)
# (scope key, label shown to the user)
_TEXT_FIELDS = (
    ("check_name", "Name"),
    ("check_description", "Description"),
    ("check_solution", "How to pass"),
)


def numbers_in_text(text: str | None) -> set[float]:
    """Every number in ``text``, written as digits or as a word up to ten."""
    found = set()
    for match in _NUMBER_RE.finditer(text or ""):
        word = match.group(1).lower()
        found.add(float(_NUMBER_WORDS.get(word, word)))
    return found


def _show(numbers: set[float]) -> str:
    shown = [str(int(n)) if n.is_integer() else str(n) for n in sorted(numbers)]
    return shown[0] if len(shown) == 1 else ", ".join(shown[:-1]) + " or " + shown[-1]


def _is_number(value: Any) -> bool:
    return isinstance(value, (int, float)) and not isinstance(value, bool)


def _leaves(rule: Any) -> set[tuple[str, Any]]:
    """(fact, value) of every leaf of a rule."""
    leaves: set[tuple[str, Any]] = set()

    def walk(node: Any) -> None:
        if isinstance(node, list):
            for child in node:
                walk(child)
        elif isinstance(node, dict):
            if "fact" in node and isinstance(node.get("value"), (str, int, float, bool)):
                leaves.add((node["fact"], node["value"]))
            for key in ("all", "any", "not", "conditions"):
                if key in node:
                    walk(node[key])

    walk(rule)
    return leaves


def _saved_leaves(scope: dict[str, Any]) -> set[tuple[str, Any]]:
    """(fact, value) of every leaf of the saved rule."""
    try:
        return _leaves(json.loads(scope.get("current_rule") or ""))
    except ValueError:
        return set()


def rule_numbers(rule: Any) -> set[float]:
    """Every numeric value a rule compares against (booleans excluded)."""
    return {float(v) for _, v in _leaves(rule) if _is_number(v)}


def text_mismatches(numbers: set[float], texts: list[tuple[str, str | None]]) -> list[str]:
    """Texts that use other numbers than the rule, as one line per number.

    ``texts`` are (label, text) pairs, e.g. ("Name", "At least 3 approvals").
    Text with no numbers, and rules with no numbers, never mismatch.
    """
    if not numbers:
        return []
    by_numbers: dict[str, list[str]] = {}
    for label, text in texts:
        text_numbers = numbers_in_text(text)
        if text_numbers and not text_numbers & numbers:
            by_numbers.setdefault(_show(text_numbers), []).append(label)
    out = []
    for text_numbers, labels in by_numbers.items():
        fields = labels[0] if len(labels) == 1 else ", ".join(labels[:-1]) + " and " + labels[-1]
        verb = "says" if len(labels) == 1 else "say"
        out.append(f"The rule uses {_show(numbers)}, but the {fields} {verb} {text_numbers}.")
    return out


def saved_mismatches(scope: dict[str, Any] | None) -> list[str]:
    """Where the saved check's text uses other numbers than its rule.

    E.g. ["The rule uses 2, but the Name, Description and How to pass say 3."]
    """
    if not scope:
        return []
    numbers = {float(v) for _, v in _saved_leaves(scope) if _is_number(v)}
    return text_mismatches(numbers, [(label, scope.get(key)) for key, label in _TEXT_FIELDS])


class _RequestCheck:
    """How a Step 1 proposal's numbers compare with the user's request."""

    def __init__(self, user_text: str, proposals: list[list[tuple[str, str, Any]]],
                 current: set[tuple[str, Any]]) -> None:
        self.asked = numbers_in_text(user_text)
        # (fact, proposed value) for changed numbers the user didn't give.
        self.unasked: list[tuple[str, float]] = []
        # (fact, value) where the rule already uses every number given.
        self.already: list[tuple[str, float]] = []
        if not self.asked:
            return
        for leaves in proposals:
            for fact, _op, value in leaves:
                if not _is_number(value) or (fact, value) in current:
                    continue  # not a number, or an unchanged condition
                if float(value) not in self.asked and (fact, float(value)) not in self.unasked:
                    self.unasked.append((fact, float(value)))
        # Only when every number the user gave is already in the rule
        # ("require two" on a rule using 2) — not for the old value in
        # "change 90 to 60".
        current_numbers = {float(v) for _, v in current if _is_number(v)}
        if self.asked <= current_numbers:
            self.already = sorted(
                {(fact, float(v)) for fact, v in current if _is_number(v) and float(v) in self.asked},
            )


def _step1_check(message: str, scope: dict[str, Any] | None, user_text: str) -> _RequestCheck | None:
    """The request check for an edit's Step 1 reply; None for any other reply."""
    if not scope or scope.get("case_type") != "check_authoring" or not scope.get("check_id"):
        return None
    if _RULE_FENCE_RE.search(message) or not _PROPOSAL_RE.search(message):
        return None
    proposals = [
        shape[1]
        for match in _PROPOSAL_RE.finditer(message)
        if (shape := _parse(match.group("body"))) is not None
    ]
    return _RequestCheck(user_text, proposals, _saved_leaves(scope))


def annotate_step1_numbers(message: str, scope: dict[str, Any] | None, user_text: str) -> str:
    """``message`` with a warning when the numbers don't add up.

    Only for a check_authoring edit's Step 1 reply (proposals, no rule
    block); every other reply is returned unchanged.
    """
    check = _step1_check(message, scope, user_text)
    if check is None:
        return message
    warnings = saved_mismatches(scope) + [
        f"You asked for {_show(check.asked)}, but the proposed rule uses {_show({v})} for `{fact}`."
        for fact, v in check.unasked
    ] + [f"The current rule already uses {_show({v})} for `{fact}`." for fact, v in check.already]
    if not warnings:
        return message
    lines = "\n".join(f"- {warning}" for warning in warnings)
    return f"{message.rstrip()}\n\n⚠ **Check before you confirm:**\n{lines}"


def step1_correction(message: str, scope: dict[str, Any] | None, user_text: str) -> str | None:
    """A note asking the model to rewrite its Step 1, or None if it's fine.

    Only when the proposal changes a number to one the user didn't ask for
    (e.g. "require two approvals" → ``≥ 1``). The orchestrator sends it to
    the model once; the user sees the rewritten Step 1.
    """
    check = _step1_check(message, scope, user_text)
    if check is None or not check.unasked:
        return None
    facts = [
        f"- The user asked for {_show(check.asked)}, but your proposed rule uses "
        f"{_show({v})} for `{fact}`."
        for fact, v in check.unasked
    ] + [f"- The current rule already uses {_show({v})} for `{fact}`." for fact, v in check.already]
    facts += [f"- {mismatch}" for mismatch in saved_mismatches(scope)]
    return "\n".join([
        "[Automatic check — not written by the user] Your Step 1 proposal doesn't match "
        "the numbers in the user's request:",
        *facts,
        "Write your Step 1 reply again, in the same format, using the number the user asked "
        "for. If the current rule already does what the user asked, say so and propose the "
        "current rule unchanged; if its name, description or How to pass say a different "
        "number, offer to update that text.",
    ])
