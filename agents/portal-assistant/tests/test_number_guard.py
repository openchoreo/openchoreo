

"""Tests for the number checks on a check_authoring edit's Step 1."""

import json

import pytest

from src.agent.number_guard import annotate_step1_numbers, numbers_in_text, saved_mismatches
from src.agent.orchestrator import _stamp_check_context


def _leaf(fact, operator, value):
    return {"fact": fact, "operator": operator, "value": value}


# The real case: the saved rule requires 2 approvals, its texts say 3.
_SAVED_RULE = {
    "all": [
        _leaf("githubDefaultBranchProtected", "equal", True),
        _leaf("githubRequiresPullRequest", "equal", True),
        _leaf("githubRequiredApprovingReviewCount", "greaterThanInclusive", 2),
    ]
}
_SCOPE = {
    "case_type": "check_authoring",
    "check_id": "c1",
    "check_name": "Default branch protection with pull requests and at least 3 approvals",
    "check_description": (
        "Fails if the repository's default branch is not protected, changes do not "
        "require pull requests, or fewer than 3 approving reviews are required before merging."
    ),
    "check_solution": "Require at least 3 approving reviews for pull requests to the default branch.",
    "current_rule": json.dumps(_SAVED_RULE),
}


def _step1(value):
    return (
        "**Current rule:** … \n\n**What I understood:** Require at least 2 approving reviews.\n\n"
        "**Proposed rule:** `githubDefaultBranchProtected` `equal` `true` AND "
        "`githubRequiresPullRequest` `equal` `true` AND "
        f"`githubRequiredApprovingReviewCount` `greaterThanInclusive` `{value}`\n\n"
        "Shall I change it to that?"
    )


# ── numbers_in_text ────────────────────────────────────────────────────


@pytest.mark.parametrize(
    ("text", "numbers"),
    [
        ("require two approvals", {2.0}),
        ("at least 3 approving reviews", {3.0}),
        ("90 days or less, not 60", {60.0, 90.0}),
        ("Two or three", {2.0, 3.0}),
        ("make the repo private", set()),
        (None, set()),
    ],
)
def test_numbers_in_text(text, numbers):
    assert numbers_in_text(text) == numbers


# ── the saved check disagrees with itself ──────────────────────────────


def test_saved_text_that_says_another_number_than_the_rule():
    assert saved_mismatches(_SCOPE) == [
        "The rule uses 2, but the Name, Description and How to pass say 3."
    ]


def test_a_consistent_check_has_no_mismatch():
    scope = {
        **_SCOPE,
        "check_name": "At least 2 approvals",
        "check_description": "Fails if fewer than 2 approving reviews are required.",
        "check_solution": "Require 2 approving reviews.",
    }
    assert saved_mismatches(scope) == []


@pytest.mark.parametrize(
    "scope",
    [
        pytest.param(
            {**_SCOPE, "current_rule": json.dumps({"all": [_leaf("githubIsArchived", "equal", False)]})},
            id="rule without numbers",
        ),
        pytest.param(
            {**_SCOPE, "check_name": "Protected", "check_description": "", "check_solution": None},
            id="text without numbers",
        ),
        pytest.param({**_SCOPE, "current_rule": "not json"}, id="unreadable rule"),
        pytest.param(None, id="no scope"),
    ],
)
def test_no_mismatch_without_numbers_on_both_sides(scope):
    assert saved_mismatches(scope) == []


def test_the_model_is_told_to_trust_the_rule_over_the_text():
    stamped = _stamp_check_context([{"role": "user", "content": "require two approvals"}], _SCOPE)

    context = stamped[0]["content"]
    assert (
        "Text vs rule: The rule uses 2, but the Name, Description and How to pass say 3. "
        "The rule is what is saved and evaluated" in context
    )
    assert context.endswith("</check-context>\nrequire two approvals")


# ── Step 1: the proposal's numbers vs the request ──────────────────────


def test_the_real_case_gets_every_warning():
    """User asked for two; the rule already uses 2; the AI proposed 1."""
    reply = annotate_step1_numbers(_step1(1), _SCOPE, "require two approvals")

    assert reply.startswith(_step1(1))
    assert reply.endswith(
        "⚠ **Check before you confirm:**\n"
        "- The rule uses 2, but the Name, Description and How to pass say 3.\n"
        "- You asked for 2, but the proposed rule uses 1 for `githubRequiredApprovingReviewCount`.\n"
        "- The current rule already uses 2 for `githubRequiredApprovingReviewCount`."
    )


def test_a_proposal_that_matches_the_request_is_not_flagged():
    scope = {**_SCOPE, "check_name": "Branch protection", "check_description": "", "check_solution": ""}
    rule_1 = json.dumps({"all": [_leaf("githubRequiredApprovingReviewCount", "greaterThanInclusive", 1)]})
    message = (
        "**Proposed rule:** `githubRequiredApprovingReviewCount` `greaterThanInclusive` `2`\n\n"
        "Shall I change it to that?"
    )

    assert annotate_step1_numbers(message, {**scope, "current_rule": rule_1}, "require 2 approvals") == message


def test_unchanged_conditions_and_booleans_are_ignored():
    scope = {**_SCOPE, "check_name": "Branch protection", "check_description": "", "check_solution": ""}
    # Proposes 3 as asked; the unchanged `true` leaves don't count.
    reply = annotate_step1_numbers(_step1(3), scope, "require 3 approvals")

    assert reply == _step1(3)


def test_a_request_without_numbers_only_gets_the_saved_text_warning():
    reply = annotate_step1_numbers(_step1(1), _SCOPE, "make it stricter")

    assert "You asked for" not in reply
    assert "- The rule uses 2, but the Name, Description and How to pass say 3." in reply


@pytest.mark.parametrize(
    ("message", "scope"),
    [
        pytest.param("Edited rule:\n\n```json\n{}\n```", _SCOPE, id="step 2"),
        pytest.param("Which value should pass?", _SCOPE, id="no proposal"),
        pytest.param(_step1(1), {**_SCOPE, "check_id": None}, id="new check"),
        pytest.param(_step1(1), {**_SCOPE, "case_type": "build_failure"}, id="other case"),
        pytest.param(_step1(1), None, id="no scope"),
    ],
)
def test_other_replies_are_unchanged(message, scope):
    assert annotate_step1_numbers(message, scope, "require two approvals") == message


# ── shared helpers used by the confirm card ────────────────────────────

from src.agent.number_guard import number_leaves, text_mismatches  # noqa: E402

_COUNT = "githubRequiredApprovingReviewCount"


def test_number_leaves_skip_booleans_and_strings():
    assert number_leaves(_SAVED_RULE) == [(_COUNT, "greaterThanInclusive", 2.0)]
    assert number_leaves({"all": [_leaf("githubVisibility", "equal", "private")]}) == []


def test_text_mismatches_group_texts_by_number():
    rule = {"all": [_leaf(_COUNT, "greaterThanInclusive", 1)]}
    assert text_mismatches(
        rule,
        [("Name", "At least 2 approvals"), ("Description", "Fails below 2"), ("How to pass", "Add 3 reviewers")],
    ) == [
        "The rule uses 1, but the Name and Description say 2.",
        "The rule uses 1, but the How to pass says 3.",
    ]


@pytest.mark.parametrize(
    ("operator", "value", "text"),
    [
        pytest.param("greaterThan", 2, "At least 3 approvals", id="> 2 is at least 3"),
        pytest.param("greaterThan", 0, "At least 1 approval", id="> 0 is at least 1"),
        pytest.param("greaterThan", 2, "More than 2 approvals", id="> 2 said as more than 2"),
        pytest.param("greaterThan", 2, "Fails if fewer than 3 approving reviews are required", id="fewer than 3"),
        pytest.param("lessThan", 90, "Fails if nothing was pushed in the past 90 days", id="< 90 as 90 days"),
        pytest.param("lessThan", 90, "Pushed at most 89 days ago", id="< 90 as at most 89"),
        pytest.param("lessThanInclusive", 90, "Pushed in the last 90 days", id="<= 90"),
    ],
)
def test_text_that_states_the_same_bound_agrees(operator, value, text):
    """Your test 7: > 2 with texts saying 3 got three false warnings."""
    assert text_mismatches({"all": [_leaf(_COUNT, operator, value)]}, [("Name", text)]) == []


@pytest.mark.parametrize(
    ("operator", "value", "text"),
    [
        pytest.param("greaterThan", 2, "At least 2 approvals", id="> 2 is not at least 2"),
        pytest.param("greaterThanInclusive", 2, "At least 3 approvals", id=">= 2 is not at least 3"),
        pytest.param("lessThanInclusive", 90, "At most 89 days", id="<= 90 is not at most 89"),
    ],
)
def test_text_one_off_from_the_rule_still_warns(operator, value, text):
    assert text_mismatches({"all": [_leaf(_COUNT, operator, value)]}, [("Name", text)])


def test_test7_three_approvals_on_greater_than_two_gets_no_warning():
    scope = {
        "case_type": "check_authoring",
        "check_id": "b",
        "check_name": "At least 1 approval",
        "check_description": "Fails if fewer than 1 approving review is required before merging pull requests",
        "check_solution": "",
        "current_rule": json.dumps({"all": [_leaf(_COUNT, "greaterThan", 0)]}),
    }
    message = f"**Proposed rule:** `{_COUNT}` `greaterThan` `2`\n\nShall I change it to that?"

    assert annotate_step1_numbers(message, scope, "Change it to 3 approvals") == message


def test_require_two_as_greater_than_two_is_still_flagged():
    scope = {**_SCOPE, "check_name": "", "check_description": "", "check_solution": "",
             "current_rule": json.dumps({"all": [_leaf(_COUNT, "greaterThanInclusive", 1)]})}
    message = f"**Proposed rule:** `{_COUNT}` `greaterThan` `2`\n\nShall I change it to that?"

    assert f"You asked for 2, but the proposed rule uses greaterThan 2 (3 or more) for `{_COUNT}`." in annotate_step1_numbers(
        message, scope, "require two approvals",
    )


# ── F1: the old value in "change 90 to 60" is not "already used" ───────


def test_changing_from_the_current_number_is_not_flagged():
    scope = {
        "case_type": "check_authoring",
        "check_id": "c2",
        "check_name": "Pushed in last 90 days",
        "check_description": "Fails if nothing has been pushed in the last 90 days",
        "current_rule": json.dumps({"all": [_leaf("githubDaysSinceLastPush", "lessThanInclusive", 90)]}),
    }
    message = (
        "**Please confirm:**\n"
        "1. **Proposed rule:** `githubDaysSinceLastPush` `lessThanInclusive` `60` — 60 days or less\n"
        "2. **Proposed rule:** `githubDaysSinceLastPush` `lessThan` `60` — less than 60 days\n\n"
        "Reply with 1 or 2 (or describe what you want)."
    )

    assert annotate_step1_numbers(message, scope, "change 90 days to 60") == message


# ── F5: the note that asks the model to rewrite Step 1 ─────────────────

from types import SimpleNamespace  # noqa: E402

from src.agent import orchestrator  # noqa: E402
from src.agent.number_guard import step1_correction  # noqa: E402


def test_a_wrong_number_gets_a_correction_with_the_facts():
    note = step1_correction(_step1(1), _SCOPE, "require two approvals")

    assert note.startswith("[Automatic check — not written by the user]")
    assert "- The user asked for 2, but your proposed rule uses 1 for `githubRequiredApprovingReviewCount`." in note
    assert "- The current rule already uses 2 for `githubRequiredApprovingReviewCount`." in note
    assert "- The rule uses 2, but the Name, Description and How to pass say 3." in note
    assert "propose the current rule unchanged" in note


@pytest.mark.parametrize(
    ("message", "user_text"),
    [
        pytest.param(_step1(2), "require two approvals", id="uses the asked number"),
        pytest.param(_step1(1), "make it stricter", id="no number asked"),
        pytest.param("Edited rule:\n\n```json\n{}\n```", "require two approvals", id="step 2"),
    ],
)
def test_no_correction_when_the_numbers_fit(message, user_text):
    assert step1_correction(message, _SCOPE, user_text) is None


def test_the_saved_text_alone_does_not_trigger_a_rewrite():
    """Text that disagrees with the rule is the check's problem, not the
    proposal's: it gets a warning, not a rewrite."""
    assert step1_correction(_step1(2), _SCOPE, "require 2 approvals please") is None


# ── F5 in the chat: rewrite once, before the user sees it ──────────────


class _Agent:
    def __init__(self, reply=None, error=None):
        self.reply, self.error, self.calls = reply, error, []

    async def ainvoke(self, payload):
        self.calls.append(payload["messages"])
        if self.error:
            raise self.error
        return {"structured_response": SimpleNamespace(message=self.reply)}


async def _chat(monkeypatch, agent, first_reply):
    async def fake_build_agent(_token, _scope, **_kwargs):
        return agent, [], {}

    async def fake_chunks(_agent, _messages, parser):
        parser.set_message(first_reply)
        return
        yield

    monkeypatch.setattr(orchestrator, "_build_agent", fake_build_agent)
    monkeypatch.setattr(orchestrator, "_yield_chunks", fake_chunks)
    return [
        json.loads(line)
        async for line in orchestrator.stream_chat(
            messages=[{"role": "user", "content": "require two approvals"}],
            token="t",
            user_sub="u",
            scope=_SCOPE,
        )
    ]


async def test_a_wrong_proposal_is_rewritten_before_the_user_sees_it(monkeypatch):
    agent = _Agent(reply=_step1(2))

    events = await _chat(monkeypatch, agent, _step1(1))

    done = events[-1]
    assert done["type"] == "done"
    assert "`greaterThanInclusive` `2`" in done["message"]
    assert "You asked for 2, but" not in done["message"]
    # The model got its first draft and the correction.
    history = agent.calls[0]
    assert history[-2] == {"role": "assistant", "content": _step1(1)}
    assert history[-1]["content"].startswith("[Automatic check")
    assert {"type": "tool_call", "tool": "check_proposal",
            "activeForm": "Double-checking the proposed rule…", "args": ""} in events


async def test_only_one_rewrite_and_the_warnings_stay_if_it_is_still_wrong(monkeypatch):
    agent = _Agent(reply=_step1(1))

    events = await _chat(monkeypatch, agent, _step1(1))

    assert len(agent.calls) == 1
    assert "You asked for 2, but the proposed rule uses 1" in events[-1]["message"]


async def test_a_failed_rewrite_keeps_the_first_reply_with_warnings(monkeypatch):
    agent = _Agent(error=RuntimeError("model down"))

    events = await _chat(monkeypatch, agent, _step1(1))

    assert events[-1]["message"].startswith(_step1(1))
    assert "You asked for 2, but the proposed rule uses 1" in events[-1]["message"]


async def test_no_rewrite_when_the_proposal_fits(monkeypatch):
    agent = _Agent(reply="unused")

    events = await _chat(monkeypatch, agent, _step1(2))

    assert agent.calls == []
    assert not any(e.get("tool") == "check_proposal" for e in events)
