# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for src.agent.orchestrator helpers.

``_stamp_current_time`` hands the model a trustworthy "now" by prefixing the
latest *user* turn with the server clock. These tests pin the contract: it
finds the latest user turn wherever it sits (not just the final message),
leaves later turns untouched, and never mutates the caller's input.
"""
import copy
from datetime import UTC, datetime

import pytest

from src.agent import orchestrator
from src.agent.orchestrator import _stamp_current_time

_FIXED = datetime(2026, 7, 14, 12, 0, 0, tzinfo=UTC)
_PREFIX = "[current server time: 2026-07-14T12:00:00+00:00]\n"


@pytest.fixture(autouse=True)
def _freeze_clock(monkeypatch):
    """Pin the server clock so the stamped prefix is deterministic."""
    monkeypatch.setattr(orchestrator, "get_current_utc", lambda: _FIXED)


def test_empty_input_returns_unchanged():
    assert _stamp_current_time([]) == []


def test_stamps_trailing_user_turn():
    out = _stamp_current_time([{"role": "user", "content": "is it fixed?"}])
    assert out == [{"role": "user", "content": f"{_PREFIX}is it fixed?"}]


def test_stamps_latest_user_turn_when_assistant_trails():
    # Latest user turn is "second" (index 1); the trailing assistant turn must
    # NOT suppress the stamp, and both other turns stay byte-for-byte identical.
    msgs = [
        {"role": "user", "content": "first"},
        {"role": "user", "content": "second"},
        {"role": "assistant", "content": "answer"},
    ]
    assert _stamp_current_time(msgs) == [
        {"role": "user", "content": "first"},
        {"role": "user", "content": f"{_PREFIX}second"},
        {"role": "assistant", "content": "answer"},
    ]


def test_no_user_turn_returns_unchanged():
    msgs = [{"role": "assistant", "content": "hi"}]
    assert _stamp_current_time(msgs) == msgs


def test_does_not_mutate_input():
    # Trailing assistant turn ensures the stamped user turn is not the last
    # element, exercising the copy-not-mutate path on an interior message.
    msgs = [
        {"role": "user", "content": "second"},
        {"role": "assistant", "content": "answer"},
    ]
    before = copy.deepcopy(msgs)
    _stamp_current_time(msgs)
    assert msgs == before


async def test_recovery_fallback_receives_stamped_user_turn(monkeypatch):
    """On a recursion-limit failure the fallback must get the SAME stamped
    "now" anchor as the primary path, not the raw unstamped messages."""
    captured: dict[str, object] = {}

    async def _fake_build_agent(token, scope, *, user_sub="", backstage_token=None):
        return object(), [], {}

    async def _boom(agent, messages, parser):
        raise RuntimeError("Recursion limit of 50 reached")
        yield  # unreachable; makes this an async generator

    class _Recovery:
        text = "recovered answer"
        source = "model"  # DoneEvent.recovery is Literal["model", "stub"]

    async def _fake_recover(*, messages, scope):
        captured["messages"] = messages
        return _Recovery()

    monkeypatch.setattr(orchestrator, "_build_agent", _fake_build_agent)
    monkeypatch.setattr(orchestrator, "_yield_chunks", _boom)
    monkeypatch.setattr(orchestrator, "recover_with_fallback", _fake_recover)

    events = [
        ev
        async for ev in orchestrator.stream_chat(
            messages=[{"role": "user", "content": "is it fixed?"}],
            token="t",
            user_sub="u",
            scope=None,
        )
    ]

    # The fallback received the stamped latest user turn — same anchor the
    # primary streaming path would have used.
    assert captured["messages"][-1]["content"] == f"{_PREFIX}is it fixed?"
    # And the recovered answer still reached the client.
    assert any("recovered answer" in ev for ev in events)


# ── Confirm card only for an approved edit ──────────────────────────

_EDIT_SCOPE = {
    "case_type": "check_authoring",
    "check_id": "c1",
    "current_rule": '{"all":[{"fact":"githubDaysSinceLastPush","operator":"lessThanInclusive","value":30}]}',
}
_STEP1 = "Proposed rule: `githubDaysSinceLastPush lessThanInclusive 60`. Shall I change it to that?"
_STEP2 = (
    "The edited rule:\n```json\n"
    '{"all":[{"fact":"githubDaysSinceLastPush","operator":"lessThanInclusive","value":60}]}\n```'
)
_CARD = {
    "type": "confirmation_required",
    "token": "signed",
    "kind": "update",
    "check_name": "Repository must have a recent push",
    "new_rule": "{}",
    "valid": True,
}


async def _turn(monkeypatch, messages, reply, scope=_EDIT_SCOPE):
    """Runs stream_chat with a model that replies ``reply``; returns (events, card calls)."""
    built = []

    async def _fake_build_agent(token, scope, *, user_sub="", backstage_token=None):
        return object(), [], {}

    async def _fake_chunks(agent, messages, parser):
        parser.set_message(reply)
        return
        yield  # makes this an async generator

    async def _fake_confirmation(message, scope, *, user_sub, backstage_token):
        built.append(message)
        return _CARD

    monkeypatch.setattr(orchestrator, "_build_agent", _fake_build_agent)
    monkeypatch.setattr(orchestrator, "_yield_chunks", _fake_chunks)
    monkeypatch.setattr(orchestrator, "build_confirmation", _fake_confirmation)
    events = [
        ev
        async for ev in orchestrator.stream_chat(
            messages=messages, token="t", user_sub="u", scope=scope, backstage_token="b",
        )
    ]
    return events, built


def _has_card(events):
    return any('"confirmation_required"' in ev for ev in events)


async def test_no_card_on_the_first_message_of_an_edit_even_with_a_rule_block(monkeypatch):
    # The model skipped Step 1 and wrote the edited rule.
    events, built = await _turn(
        monkeypatch, [{"role": "user", "content": "Change it to 60 and test it on order-api"}], _STEP2,
    )

    assert built == []
    assert not _has_card(events)
    assert '"done"' in events[-1]  # the reply itself still arrives


async def test_an_approved_step1_gets_the_card(monkeypatch):
    events, built = await _turn(
        monkeypatch,
        [
            {"role": "user", "content": "Change it to 60 and test it on order-api"},
            {"role": "assistant", "content": _STEP1},
            {"role": "user", "content": "yes"},
        ],
        _STEP2,
    )

    assert built == [_STEP2]
    assert _has_card(events)


async def test_a_new_request_after_step1_gets_no_card(monkeypatch):
    events, built = await _turn(
        monkeypatch,
        [
            {"role": "user", "content": "Change it to 60"},
            {"role": "assistant", "content": _STEP1},
            {"role": "user", "content": "make it 90 instead"},
        ],
        _STEP2,
    )

    assert built == []
    assert not _has_card(events)


async def test_a_new_check_still_gets_its_card_on_the_first_message(monkeypatch):
    events, built = await _turn(
        monkeypatch,
        [{"role": "user", "content": "Repositories must be private"}],
        _STEP2,
        scope={"case_type": "check_authoring"},
    )

    assert built == [_STEP2]
    assert _has_card(events)


async def test_save_this_still_returns_the_card_without_a_model_call(monkeypatch):
    from src.agent import confirm_card

    async def _fake_confirmation(message, scope, *, user_sub, backstage_token):
        return _CARD if "```" in message else None

    async def _no_agent(*args, **kwargs):
        raise AssertionError("save this must not call the model")

    monkeypatch.setattr(confirm_card, "build_confirmation", _fake_confirmation)
    monkeypatch.setattr(orchestrator, "_build_agent", _no_agent)
    events = [
        ev
        async for ev in orchestrator.stream_chat(
            messages=[
                {"role": "user", "content": "Change it to 60"},
                {"role": "assistant", "content": _STEP1},
                {"role": "user", "content": "yes"},
                {"role": "assistant", "content": _STEP2},
                {"role": "user", "content": "save it"},
            ],
            token="t", user_sub="u", scope=_EDIT_SCOPE, backstage_token="b",
        )
    ]

    assert _has_card(events)


@pytest.mark.parametrize("answer", [
    "yes", "Yes, go ahead", "ok", "1", "2.", "option 2", "(1)", "the first one", "sounds good",
])
def test_approvals_of_a_step1_question(answer):
    messages = [
        {"role": "user", "content": "Change it to 60"},
        {"role": "assistant", "content": _STEP1},
        {"role": "user", "content": answer},
    ]
    assert orchestrator._edit_card_allowed(messages, _EDIT_SCOPE)


@pytest.mark.parametrize("answer", [
    "no", "make it 90", "60", "what does this check do?", "yesterday's pushes", "",
])
def test_non_approvals_of_a_step1_question(answer):
    messages = [
        {"role": "user", "content": "Change it to 60"},
        {"role": "assistant", "content": _STEP1},
        {"role": "user", "content": answer},
    ]
    assert not orchestrator._edit_card_allowed(messages, _EDIT_SCOPE)


def test_an_approval_after_a_step2_reply_is_not_a_new_confirmation():
    # "ok" after the card was shown answers no Step 1 question.
    messages = [
        {"role": "user", "content": "Change it to 60"},
        {"role": "assistant", "content": _STEP1},
        {"role": "user", "content": "yes"},
        {"role": "assistant", "content": _STEP2},
        {"role": "user", "content": "ok"},
    ]
    assert not orchestrator._edit_card_allowed(messages, _EDIT_SCOPE)
