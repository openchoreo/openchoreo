# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Messages as the drawer sends them when the user clicks a check authoring
card's button: the button's text with its action. Only a click decides the
flow; a typed message is a new request for the model."""

from typing import Any

from src.agent import a2ui
from src.agent.ask_view import KEEP_MESSAGE
from src.agent.check_authoring import _CHOICE_LINE_RE
from src.agent.rule_view import proposed_conditions


def _message(content: str, name: str, **context: Any) -> dict[str, Any]:
    action = {"name": name, "context": context} if context else {"name": name}
    return {"role": "user", "content": content, "action": action}


def click_yes(step1: str) -> dict[str, Any]:
    """The Yes of the Step 1 question ``step1`` (one proposal), with the rule
    its card carries when code can read it."""
    leaves = (proposed_conditions(step1) or {}).get(1)
    return _message("yes", "confirm_edit", **a2ui._rule_context(leaves))


def click_choice(step1: str, number: int) -> dict[str, Any]:
    """Numbered choice ``number`` of ``step1``, with the rule it carries;
    for one unnumbered proposal, its card has Yes instead."""
    if not _CHOICE_LINE_RE.search(step1):
        return click_yes(step1)
    leaves = (proposed_conditions(step1) or {}).get(number)
    return _message(str(number), "pick_proposal", choice=number, **a2ui._rule_context(leaves))


def click_no() -> dict[str, Any]:
    return _message("no", "reject_edit")


def click_keep() -> dict[str, Any]:
    """The question card's Keep the current rule."""
    return _message(KEEP_MESSAGE, "keep_rule")


def click_test(entity_ref: str) -> dict[str, Any]:
    """The test picker's Test on ``entity_ref``."""
    return _message(f"Test it on {entity_ref}", "test", entityRef=entity_ref)


def click_skip_test() -> dict[str, Any]:
    return _message("Skip the test", "skip_test")


def click_example(words: str) -> dict[str, Any]:
    """The beginner welcome's example button, which sends ``words``."""
    return _message(words, "try_example")
