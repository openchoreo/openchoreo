# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for the code-side check of an edit reply's suggested changes."""
import json

import pytest

from src.agent import edit_suggestions
from src.agent.edit_suggestions import affected_fields, complete_suggestions

_PR = {"fact": "githubRequiresPullRequest", "operator": "equal", "value": True}
_STATUS = {"fact": "githubRequiresStatusChecks", "operator": "equal", "value": True}


def _scope(rule, **text):
    return {"case_type": "check_authoring", "check_id": "abc", "current_rule": json.dumps(rule), **text}


def _reply(rule, tail):
    return f"Edited rule:\n\n```json\n{json.dumps({'conditions': rule})}\n```\n\n{tail}"


@pytest.fixture
def rewrites(monkeypatch):
    """Fake the rewrite model call; records which fields were asked for."""
    calls = []

    async def fake(scope, labels, old_rule, new_rule):
        calls.append(labels)
        return {label: f"NEW {label}" for label in labels}

    monkeypatch.setattr(edit_suggestions, "_rewrite", fake)
    return calls


# ── which fields an edit affects ───────────────────────────────────────


def test_removing_a_condition_affects_text_naming_its_fact():
    scope = _scope({"all": [_PR, _STATUS]},
                   check_name="PRs and status checks required",
                   check_description="Fails unless pull requests and status checks are required")
    assert affected_fields(scope, {"all": [_PR, _STATUS]}, {"all": [_PR]}) == ["Name", "Description"]


def test_changing_a_value_affects_text_with_the_old_value():
    old = {"all": [{"fact": "githubRequiredApprovingReviewCount", "operator": "greaterThanInclusive", "value": 1}]}
    new = {"all": [{"fact": "githubRequiredApprovingReviewCount", "operator": "greaterThanInclusive", "value": 2}]}
    scope = _scope(old, check_name="At least 1 approval",
                   check_description="Fails if fewer than 1 approving review is required before merging")
    assert affected_fields(scope, old, new) == ["Name", "Description"]


def test_unrelated_text_is_not_affected():
    old = {"all": [{"fact": "githubDaysSinceLastPush", "operator": "lessThanInclusive", "value": 90}]}
    new = {"all": [{"fact": "githubDaysSinceLastPush", "operator": "lessThanInclusive", "value": 60}]}
    scope = _scope(old, check_name="Repo is active", check_description="Fails if the repository looks inactive")
    assert affected_fields(scope, old, new) == []


def test_replacing_a_fact_affects_text_naming_the_old_fact():
    old = {"all": [{"fact": "githubAllowsDeletions", "operator": "equal", "value": False}]}
    new = {"all": [{"fact": "githubAllowsForcePushes", "operator": "equal", "value": False}]}
    scope = _scope(old, check_name="Branch deletion blocked", check_description="Fails if the branch can be deleted")
    assert affected_fields(scope, old, new) == ["Name", "Description"]


# ── completing the reply ───────────────────────────────────────────────


async def test_none_reply_gets_the_missed_fields_as_copyable_bullets(rewrites):
    """Your test 6: the model answered "None" although both texts mention status checks."""
    scope = _scope({"all": [_PR, _STATUS]},
                   check_name="PRs and status checks required",
                   check_description="Fails unless pull requests and status checks are required")
    reply = _reply({"all": [_PR]}, "Suggested related changes:\n\n- None — the name, description and How to pass text still match the new rule.")

    out = await complete_suggestions(reply, scope)

    assert rewrites == [["Name", "Description"]]
    assert out.endswith(
        "Suggested related changes:\n"
        "- Name: `PRs and status checks required` → `NEW Name`\n"
        "- Description: `Fails unless pull requests and status checks are required` → `NEW Description`"
    )
    assert out.startswith("Edited rule:\n\n```json")


async def test_only_the_missed_field_is_asked_for(rewrites):
    old = {"all": [{"fact": "githubRequiredApprovingReviewCount", "operator": "greaterThanInclusive", "value": 1}]}
    new = {"all": [{"fact": "githubRequiredApprovingReviewCount", "operator": "greaterThanInclusive", "value": 2}]}
    scope = _scope(old, check_name="At least 1 approval",
                   check_description="Fails if fewer than 1 approving review is required before merging")
    reply = _reply(new, "Suggested related changes:\n- Name: `At least 1 approval` → `At least 2 approvals`")

    out = await complete_suggestions(reply, scope)

    assert rewrites == [["Description"]]
    assert "- Name: `At least 1 approval` → `At least 2 approvals`" in out
    assert "- Description: `Fails if fewer than 1 approving review is required before merging` → `NEW Description`" in out


async def test_complete_reply_needs_no_extra_call(rewrites):
    scope = _scope({"all": [_PR, _STATUS]}, check_name="PRs and status checks required")
    reply = _reply({"all": [_PR]}, "Suggested related changes:\n- **Name:** `PRs and status checks required` → `PRs required`")

    out = await complete_suggestions(reply, scope)

    assert rewrites == []
    assert "- Name: `PRs and status checks required` → `PRs required`" in out


async def test_unaffected_edit_keeps_the_none_bullet(rewrites):
    old = {"all": [{"fact": "githubDaysSinceLastPush", "operator": "lessThanInclusive", "value": 90}]}
    new = {"all": [{"fact": "githubDaysSinceLastPush", "operator": "lessThanInclusive", "value": 60}]}
    scope = _scope(old, check_name="Repo is active", check_description="Fails if the repository looks inactive")

    out = await complete_suggestions(_reply(new, "Suggested related changes:\n- None"), scope)

    assert rewrites == []
    assert out.endswith("- None — the name, description and How to pass text still match the new rule.")


async def test_invented_current_text_for_an_empty_field_becomes_new(rewrites):
    """Test 6 again: How to pass was empty, but the model showed a made-up current text."""
    scope = _scope({"all": [_PR, _STATUS]}, check_name="PRs required")
    reply = _reply({"all": [_PR]},
                   "Suggested related changes:\n- Solution: `Fails unless both are required` → `Turn on required pull requests`.")

    out = await complete_suggestions(reply, scope)

    assert "- How to pass (new): `Turn on required pull requests`" in out
    assert "Fails unless both are required" not in out


async def test_rewrite_failure_keeps_the_models_suggestions(monkeypatch):
    async def boom(*_args):
        raise TimeoutError

    monkeypatch.setattr(edit_suggestions, "_rewrite", boom)
    scope = _scope({"all": [_PR, _STATUS]},
                   check_name="PRs and status checks required",
                   check_description="Fails unless pull requests and status checks are required")
    reply = _reply({"all": [_PR]}, "Suggested related changes:\n- Name: `x` → `PRs required`")

    out = await complete_suggestions(reply, scope)

    assert "- Name: `PRs and status checks required` → `PRs required`" in out


@pytest.mark.parametrize(
    "message, scope",
    [
        # Step 1 question — no rule block yet.
        ("**Current rule:** … Shall I remove it?", _scope({"all": [_PR]}, check_name="x")),
        # New check, not an edit.
        (_reply({"all": [_PR]}, "Name: PRs required"), {"case_type": "check_authoring"}),
        # Another chat type.
        (_reply({"all": [_PR]}, ""), {"case_type": "build_failure", "check_id": "abc"}),
        (_reply({"all": [_PR]}, ""), None),
    ],
)
async def test_other_replies_are_returned_unchanged(message, scope, rewrites):
    assert await complete_suggestions(message, scope) == message
    assert rewrites == []


@pytest.mark.parametrize(
    "new_rule",
    [
        {"any": [{"fact": "githubVisibility", "operator": "equal", "value": "private"},
                 {"fact": "githubVisibility", "operator": "equal", "value": "internal"}]},
        {"all": [{"fact": "githubVisibility", "operator": "in", "value": ["private", "internal"]}]},
        {"all": [{"fact": "githubVisibility", "operator": "notEqual", "value": "public"}]},
    ],
)
def test_allowing_another_value_affects_text_with_the_kept_value(new_rule):
    """Test 7: "allow internal repos too" — every correct form leaves
    "Repo must be private" outdated, even when the private leaf is kept."""
    old = {"all": [{"fact": "githubVisibility", "operator": "equal", "value": "private"}]}
    scope = _scope(old, check_name="Repo must be private", check_description="Fails if the repository is not private")
    assert affected_fields(scope, old, new_rule) == ["Name", "Description"]
