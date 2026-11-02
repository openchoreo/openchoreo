# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for the per-case tool filter in the agent builder."""
import json
from dataclasses import dataclass

from src.agent.builder import (
    _current_rule_summary,
    _filter_tools_for_case,
    _narrow_tools_for_edit,
    _rule_value_mentions,
)


@dataclass
class _FakeTool:
    name: str
    description: str = ""


def _names(tools):
    return sorted(t.name for t in tools)


def test_check_authoring_keeps_only_backstage_read_tools():
    tools = [
        _FakeTool(name=n)
        for n in (
            # Backstage check tools.
            "list_checks", "get_check", "list_fact_schemas",
            "get_entity_facts", "dry_run_check", "create_check",
            # OpenChoreo / observability tools the case doesn't need.
            "list_components", "query_component_logs", "create_component",
        )
    ]

    filtered = _filter_tools_for_case(tools, "check_authoring")

    assert _names(filtered) == [
        "dry_run_check", "get_check", "get_entity_facts",
        "list_checks", "list_fact_schemas",
    ]


def test_check_authoring_drops_create_check_as_a_write():
    filtered = _filter_tools_for_case([_FakeTool(name="create_check")], "check_authoring")

    assert filtered == []


# ── _rule_value_mentions ───────────────────────────────────────────────


def _edit_scope(rule, **text):
    return {"check_id": "abc", "current_rule": json.dumps(rule), **text}


_APPROVALS = {"all": [{"fact": "githubRequiredApprovingReviewCount", "operator": "greaterThanInclusive", "value": 1}]}


def test_mentions_find_the_rule_value_in_name_and_description():
    scope = _edit_scope(
        _APPROVALS,
        check_name="At least 1 approval",
        check_description="Fails if fewer than 1 approving review is required before merging",
        check_solution="Turn on required reviews in branch protection",
    )
    assert _rule_value_mentions(scope) == [
        {"field": "Name", "values": ["1"]},
        {"field": "Description", "values": ["1"]},
    ]


def test_mentions_match_whole_values_only():
    # "1" must not match inside "10" or "1.5".
    scope = _edit_scope(_APPROVALS, check_name="Needs 10 reviewers", check_description="v1.5 policy")
    assert _rule_value_mentions(scope) == []


def test_mentions_are_case_insensitive_for_strings_and_skip_booleans():
    rule = {"all": [
        {"fact": "githubVisibility", "operator": "notEqual", "value": "public"},
        {"fact": "githubIsArchived", "operator": "equal", "value": False},
    ]}
    scope = _edit_scope(rule, check_name="Repo not Public", check_description="false positives are rare")
    assert _rule_value_mentions(scope) == [{"field": "Name", "values": ["public"]}]


def test_mentions_empty_without_a_parseable_rule():
    assert _rule_value_mentions({"check_id": "abc", "check_name": "x 1"}) == []
    assert _rule_value_mentions(_edit_scope({}, check_name="x")) == []


# ── _narrow_tools_for_edit ─────────────────────────────────────────────

_CHECK_TOOLS = ["list_checks", "get_check", "list_fact_schemas", "get_entity_facts", "dry_run_check"]


def test_edit_chat_keeps_only_dry_run_check():
    tools = [_FakeTool(name=n) for n in _CHECK_TOOLS]
    scope = {"case_type": "check_authoring", "check_id": "abc", "current_rule": '{"all":[]}'}
    assert _names(_narrow_tools_for_edit(tools, scope)) == ["dry_run_check"]


def test_edit_chat_without_current_rule_keeps_get_check_as_fallback():
    tools = [_FakeTool(name=n) for n in _CHECK_TOOLS]
    scope = {"case_type": "check_authoring", "check_id": "abc"}
    assert _names(_narrow_tools_for_edit(tools, scope)) == ["dry_run_check", "get_check"]


def test_new_check_and_other_cases_keep_all_tools():
    tools = [_FakeTool(name=n) for n in _CHECK_TOOLS]
    assert _narrow_tools_for_edit(tools, {"case_type": "check_authoring"}) == tools
    assert _narrow_tools_for_edit(tools, {"case_type": "build_failure", "check_id": "abc"}) == tools
    assert _narrow_tools_for_edit(tools, None) == tools


# ── _current_rule_summary ──────────────────────────────────────────────


def test_summary_of_a_single_condition():
    scope = _edit_scope({"all": [{"fact": "githubAllowsDeletions", "operator": "equal", "value": False}]})
    assert _current_rule_summary(scope) == "`githubAllowsDeletions` `equal` `false`"


def test_summary_joins_groups_and_parenthesises_nested_ones():
    rule = {"all": [
        {"fact": "githubRequiresPullRequest", "operator": "equal", "value": True},
        {"any": [
            {"fact": "githubVisibility", "operator": "equal", "value": "private"},
            {"fact": "githubVisibility", "operator": "in", "value": ["internal"]},
        ]},
    ]}
    assert _current_rule_summary(_edit_scope(rule)) == (
        "`githubRequiresPullRequest` `equal` `true` AND "
        '(`githubVisibility` `equal` `private` OR `githubVisibility` `in` `["internal"]`)'
    )


def test_summary_handles_not_and_a_conditions_wrapper():
    rule = {"conditions": {"not": {"any": [{"fact": "githubVisibility", "operator": "equal", "value": "public"}]}}}
    assert _current_rule_summary(_edit_scope(rule)) == "NOT (`githubVisibility` `equal` `public`)"


def test_summary_is_none_without_a_parseable_rule():
    assert _current_rule_summary({"check_id": "abc"}) is None
