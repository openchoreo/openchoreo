# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for running the dry-run the user asked for when the model didn't."""

import json

import pytest

from src.agent import requested_test
from src.agent.requested_test import add_requested_test, requested_entity

_RULE = {"all": [{"fact": "githubDaysSinceLastPush", "operator": "lessThan", "value": 90}]}
_CARD = {
    "type": "confirmation_required",
    "kind": "update",
    "check_name": "Repo recently pushed",
    "fact_ids": ["githubRepositoryFactRetriever"],
    "new_rule": json.dumps(_RULE, indent=2),
    "valid": True,
}
_STEP2 = "Edited rule:\n\n```json\n{}\n```"


def _chat(*user_turns):
    out = []
    for text in user_turns:
        out += [{"role": "user", "content": text}, {"role": "assistant", "content": "…"}]
    return out[:-1]


def test_test6_the_yes_after_step1_still_tests_the_named_component():
    """Your test 6: the request named order-api; the next turn was just "1"."""
    messages = _chat("Change it to 90 days and test it on order-api", "1")

    assert requested_entity(_STEP2, messages, _CARD) == "component:default/order-api"


@pytest.mark.parametrize(
    ("text", "ref"),
    [
        ("dry-run it on `component:prod/payments`", "component:prod/payments"),
        ("try this on component:order-api", "component:default/order-api"),
        ("run the check against the component greeter", "component:default/greeter"),
    ],
)
def test_entity_refs_are_completed(text, ref):
    assert requested_entity(_STEP2, _chat(text), _CARD) == ref


@pytest.mark.parametrize(
    ("message", "messages", "card"),
    [
        pytest.param(_STEP2, _chat("Change it to 3 approvals", "yes"), _CARD, id="no test asked (test 7)"),
        pytest.param(_STEP2, _chat("Require status checks to run on pull requests"), _CARD, id="run on is not a test"),
        pytest.param("**Tested on** `component:default/order-api`\n\n" + _STEP2,
                     _chat("change to 90 and test it on order-api"), _CARD, id="model already tested"),
        pytest.param(_STEP2, _chat("test it on order-api"), None, id="no card"),
        pytest.param(_STEP2, _chat("test it on order-api"), {**_CARD, "valid": False}, id="invalid rule"),
        pytest.param(_STEP2, _chat("test it on order-api", "yes", "rename it"), _CARD, id="asked three turns ago"),
    ],
)
def test_no_test_without_a_fresh_request_and_an_untested_valid_card(message, messages, card):
    assert requested_entity(message, messages, card) is None


@pytest.fixture
def backstage(monkeypatch):
    calls = []

    async def tools_as_user(_auth):
        return {}

    async def call(_tools, name, args):
        calls.append((name, args))
        if isinstance(backstage.result, Exception):
            raise backstage.result
        return backstage.result

    monkeypatch.setattr(requested_test, "backstage_tools_as_user", tools_as_user)
    monkeypatch.setattr(requested_test, "call_backstage_tool", call)
    backstage.calls = calls
    return backstage


async def test_the_card_rule_is_dry_run_and_summarised(backstage):
    backstage.result = {"status": "failed", "factValues": {"githubDaysSinceLastPush": 129}, "reasons": []}

    out = await add_requested_test(_STEP2, "component:default/order-api", _CARD, backstage_token="t")

    assert out == (
        "**Tested on** `component:default/order-api`\n"
        "- Actual facts: `githubDaysSinceLastPush` = `129`\n"
        "- Dry-run result: **Failed** — it does not meet the edited rule.\n\n" + _STEP2
    )
    [(name, args)] = backstage.calls
    assert name == "dry_run_check"
    assert args["entityRef"] == "component:default/order-api"
    assert args["check"]["factIds"] == ["githubRepositoryFactRetriever"]
    assert json.loads(args["check"]["rule"]["conditions"]) == _RULE


async def test_a_failed_dry_run_still_says_it_was_tried(backstage):
    backstage.result = RuntimeError("No entity component:default/nope in the catalog.")

    out = await add_requested_test(_STEP2, "component:default/nope", _CARD, backstage_token="t")

    assert out.startswith(
        "**Tested on** `component:default/nope`\n"
        "- Dry-run result: could not run — No entity component:default/nope in the catalog."
    )
