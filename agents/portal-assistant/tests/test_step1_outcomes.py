# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for the code-computed pass/fail results on Step 1 proposals."""
import json

import pytest

from src.agent.step1_outcomes import annotate_new_check, annotate_proposals

_FACTS = [{
    "id": "githubRepositoryFactRetriever",
    "facts": [
        {"name": "githubVisibility", "type": "string", "description": "Repository visibility: public, private, or internal"},
        {"name": "githubAllowsForcePushes", "type": "boolean", "description": "Whether force pushes to the branch are allowed"},
        {"name": "githubDaysSinceLastPush", "type": "integer", "description": "Whole days since anything was last pushed"},
    ],
}]


def _scope(rule):
    return {
        "case_type": "check_authoring",
        "check_id": "abc",
        "current_rule": json.dumps(rule),
        "available_fact_retrievers": _FACTS,
    }


_NOT_PUBLIC = {"all": [{"fact": "githubVisibility", "operator": "notEqual", "value": "public"}]}


def test_test8_wrong_explanation_is_replaced_and_current_rule_choice_dropped():
    """Your test 8 reply: option 1's explanation was wrong, option 2 was the current rule."""
    reply = (
        "**Current rule:** `githubVisibility` `notEqual` `public` — private and internal pass.\n\n"
        "**What I understood:** Only internal repositories should pass.\n\n"
        "**Please confirm:**\n"
        "1. **Proposed rule:** `githubVisibility` `equal` `internal` — public fail and private pass\n"
        "2. **Proposed rule:** `githubVisibility` `notEqual` `public` — must not be public\n\n"
        "Reply with 1 or 2 (or describe what you want)."
    )
    out = annotate_proposals(reply, _scope(_NOT_PUBLIC))
    assert "1. **Proposed rule:** `githubVisibility` `equal` `internal` — internal ✅ pass · public ❌ fail · private ❌ fail" in out
    assert "private pass" not in out
    assert "`notEqual` `public` — must not be public" not in out
    assert "2." not in out
    assert "Reply yes (or describe what you want)." in out
    # The Current rule line itself is never touched.
    assert "**Current rule:** `githubVisibility` `notEqual` `public` — private and internal pass." in out


def test_single_proposal_gets_its_result():
    old = {"all": [{"fact": "githubVisibility", "operator": "equal", "value": "private"}]}
    reply = "**Proposed rule:** `githubVisibility` `in` `[\"private\", \"internal\"]`\n\nShall I change it to that?"
    out = annotate_proposals(reply, _scope(old))
    assert "— private ✅ pass · internal ✅ pass · public ❌ fail" in out


def test_or_of_two_equals_is_evaluated_as_any():
    old = {"all": [{"fact": "githubVisibility", "operator": "equal", "value": "private"}]}
    reply = "**Proposed rule:** `githubVisibility` `equal` `private` OR `githubVisibility` `equal` `internal`"
    assert "private ✅ pass · internal ✅ pass · public ❌ fail" in annotate_proposals(reply, _scope(old))


def test_the_all_trap_shows_that_everything_fails():
    """`all` of two different equals can never pass — the result makes that visible."""
    old = {"all": [{"fact": "githubVisibility", "operator": "equal", "value": "private"}]}
    reply = "**Proposed rule:** `githubVisibility` `equal` `private` AND `githubVisibility` `equal` `internal`"
    assert "public ❌ fail · private ❌ fail · internal ❌ fail" in annotate_proposals(reply, _scope(old))


def test_boolean_fact_lists_true_and_false():
    old = {"all": [{"fact": "githubAllowsDeletions", "operator": "equal", "value": False}]}
    reply = "**Proposed rule:** `githubAllowsForcePushes` `equal` `false`"
    assert "— false ✅ pass · true ❌ fail" in annotate_proposals(reply, _scope(old))


def test_numbers_are_left_as_the_model_wrote_them():
    old = {"all": [{"fact": "githubDaysSinceLastPush", "operator": "lessThanInclusive", "value": 90}]}
    reply = "1. **Proposed rule:** `githubDaysSinceLastPush` `lessThanInclusive` `60` — 60 days or less"
    assert annotate_proposals(reply, _scope(old)) == reply


@pytest.mark.parametrize(
    "message, scope",
    [
        # Step 2 reply with a rule block.
        ("Edited rule:\n\n```json\n{}\n```\n**Proposed rule:** `githubVisibility` `equal` `internal`", _scope(_NOT_PUBLIC)),
        # Old-style reply without Proposed rule lines.
        ("Shall I change it to internal only?", _scope(_NOT_PUBLIC)),
        # Not an edit chat.
        ("**Proposed rule:** `githubVisibility` `equal` `internal`", {"case_type": "check_authoring"}),
        ("**Proposed rule:** `githubVisibility` `equal` `internal`", None),
    ],
)
def test_other_replies_are_unchanged(message, scope):
    assert annotate_proposals(message, scope) == message


def _new_check_reply(value):
    return (
        "Name: Repo not archived\n\n"
        "Description: Fails if the component's GitHub repository has been archived\n\n"
        "Rule (json-rules-engine conditions)\n"
        "```json\n"
        f'{{ "conditions": {{ "all": [ {{ "fact": "githubAllowsForcePushes", "operator": "equal", "value": {value} }} ] }} }}\n'
        "```\n\n"
        "Want me to test it on a component?"
    )


def _new_scope():
    return {"case_type": "check_authoring", "available_fact_retrievers": _FACTS}


@pytest.mark.parametrize(("value", "line"), [
    ("false", "**Who passes:** `githubAllowsForcePushes` — false ✅ pass · true ❌ fail"),
    ("true", "**Who passes:** `githubAllowsForcePushes` — true ✅ pass · false ❌ fail"),
])
def test_new_check_shows_who_passes_under_the_rule(value, line):
    out = annotate_new_check(_new_check_reply(value), _new_scope())
    assert f"```\n\n{line}\n\nWant me to test" in out


@pytest.mark.parametrize("scope", [
    {**_new_scope(), "check_id": "abc"},  # an edit has its own Step 1 results
    {**_new_scope(), "case_type": "chat"},
    {"case_type": "check_authoring"},  # values unknown
])
def test_new_check_line_only_when_values_are_known(scope):
    reply = _new_check_reply("false")
    assert annotate_new_check(reply, scope) == reply


def test_new_check_line_skips_number_rules():
    reply = _new_check_reply("false").replace(
        '"githubAllowsForcePushes", "operator": "equal", "value": false',
        '"githubDaysSinceLastPush", "operator": "lessThan", "value": 90',
    )
    assert annotate_new_check(reply, _new_scope()) == reply
