# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for src.agent.orchestrator helpers.

``_stamp_current_time`` hands the model a trustworthy "now" by prefixing the
latest *user* turn with the server clock. These tests pin the contract: it
finds the latest user turn wherever it sits (not just the final message),
leaves later turns untouched, and never mutates the caller's input.
"""
import copy
import json
from datetime import UTC, datetime
from types import SimpleNamespace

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

    async def _fake_build_agent(token, scope, *, user_sub="", backstage_token=None, edit_phase=None):
        return object(), [], {}

    async def _boom(agent, messages, parser, **_kwargs):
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
_FIRST = [{"role": "user", "content": "Change it to 60 and test it on order-api"}]
_CARD = {
    "type": "confirmation_required",
    "token": "signed",
    "kind": "update",
    "check_name": "Repository must have a recent push",
    "new_rule": "{}",
    "valid": True,
}


async def _turn(monkeypatch, messages, reply, scope=_EDIT_SCOPE, agent=None, seen=None):
    """Runs stream_chat with a model that replies ``reply``; returns (events, card calls).

    ``seen`` gets the edit phase the agent was built with and the messages the
    model was sent.
    """
    built = []
    seen = {} if seen is None else seen

    async def _fake_build_agent(token, scope, *, user_sub="", backstage_token=None, edit_phase=None):
        seen["edit_phase"] = edit_phase
        return agent or object(), [], {}

    async def _fake_chunks(agent, messages, parser, **_kwargs):
        seen["messages"] = messages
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


_TWO_CHOICES = (
    "**Please confirm:**\n"
    "1. **Proposed rule:** `githubDaysSinceLastPush` `lessThanInclusive` `60` — 60 or less\n"
    "2. **Proposed rule:** `githubDaysSinceLastPush` `lessThan` `60` — less than 60\n\n"
    "Reply with 1 or 2."
)


def _phase(step1, answer):
    return orchestrator._edit_phase([
        {"role": "user", "content": "Change it to 60"},
        {"role": "assistant", "content": step1},
        {"role": "user", "content": answer},
    ], _EDIT_SCOPE)


@pytest.mark.parametrize("answer", ["yes", "Yes, go ahead!", "ok", "yes please", "sounds good", "1"])
def test_approvals_of_a_single_proposal(answer):
    assert _phase(_STEP1, answer) == "apply"


@pytest.mark.parametrize("answer", [
    "yes change to 70", "make it 90", "2", "must be private", "60", "what does this check do?",
    "yesterday's pushes", "no", "",
])
def test_non_approvals_of_a_single_proposal(answer):
    assert _phase(_STEP1, answer) == "propose"


@pytest.mark.parametrize("answer", ["1", "2.", "option 2", "the first one", "yes, 1", "1 please", "(2)"])
def test_picks_of_a_listed_choice(answer):
    assert _phase(_TWO_CHOICES, answer) == "apply"


@pytest.mark.parametrize("answer", ["yes", "ok", "3", "1 and make it 90", "60", "the third one"])
def test_non_picks_of_a_listed_choice(answer):
    # "yes" doesn't say which choice; 3 wasn't offered.
    assert _phase(_TWO_CHOICES, answer) == "propose"


def test_an_approval_after_a_step2_reply_is_not_a_new_confirmation():
    # "ok" after the card was shown answers no Step 1 question.
    messages = [
        {"role": "user", "content": "Change it to 60"},
        {"role": "assistant", "content": _STEP1},
        {"role": "user", "content": "yes"},
        {"role": "assistant", "content": _STEP2},
        {"role": "user", "content": "ok"},
    ]
    assert orchestrator._edit_phase(messages, _EDIT_SCOPE) == "propose"


def test_the_first_message_of_an_edit_is_propose():
    assert orchestrator._edit_phase(_FIRST, _EDIT_SCOPE) == "propose"


def test_a_new_check_has_no_edit_phase():
    assert orchestrator._edit_phase(_FIRST, {"case_type": "check_authoring"}) is None


async def test_a_changed_value_gets_no_tools_no_card_and_the_note(monkeypatch):
    # "yes change to 70": the model wrote a rule for 70, which wasn't proposed.
    seen = {}
    agent = _RewriteAgent(reply="Proposed rule: `githubDaysSinceLastPush` ≤ `70`. Shall I change it to that?")

    events, built = await _turn(
        monkeypatch,
        [*_FIRST, {"role": "assistant", "content": _STEP1}, {"role": "user", "content": "yes change to 70"}],
        _STEP2,
        agent=agent,
        seen=seen,
    )

    assert seen["edit_phase"] == "propose"  # DryRunStop: no tools
    assert seen["messages"][-1]["content"].endswith(orchestrator._NOT_APPROVED_NOTE)
    assert "yes change to 70" in seen["messages"][-1]["content"]
    assert built == []
    assert not _has_card(events)
    assert len(agent.calls) == 1  # the rule reply was rewritten as a question
    assert "70" in _done_message(events) and "```" not in _done_message(events)


async def test_the_first_message_gets_no_note(monkeypatch):
    seen = {}

    await _turn(monkeypatch, _FIRST, _STEP1, seen=seen)

    assert seen["edit_phase"] == "propose"
    assert orchestrator._NOT_APPROVED_NOTE not in seen["messages"][-1]["content"]


async def test_an_approval_builds_the_agent_with_tools(monkeypatch):
    seen = {}

    await _turn(
        monkeypatch,
        [*_FIRST, {"role": "assistant", "content": _STEP1}, {"role": "user", "content": "yes"}],
        _STEP2,
        seen=seen,
    )

    assert seen["edit_phase"] == "apply"
    assert orchestrator._NOT_APPROVED_NOTE not in seen["messages"][-1]["content"]


# ── A first edit reply that skipped Step 1 is rewritten ─────────────

class _RewriteAgent:
    """The agent's second, non-streamed run: returns ``reply`` or raises ``error``."""

    def __init__(self, reply=None, error=None):
        self.reply, self.error, self.calls = reply, error, []

    async def ainvoke(self, payload):
        self.calls.append(payload["messages"])
        if self.error:
            raise self.error
        return {"structured_response": SimpleNamespace(message=self.reply)}


def _done_message(events):
    return json.loads(events[-1])["message"]


async def test_a_first_edit_reply_with_a_rule_is_rewritten_as_the_step1_question(monkeypatch):
    agent = _RewriteAgent(reply=_STEP1)

    events, built = await _turn(monkeypatch, _FIRST, _STEP2, agent=agent)

    assert len(agent.calls) == 1
    history = agent.calls[0]
    assert history[-2] == {"role": "assistant", "content": _STEP2}
    assert history[-1]["content"] == orchestrator._STEP1_NOTE
    assert _done_message(events) == _STEP1
    assert built == []  # no card, so no validation by the card either
    assert not _has_card(events)
    assert any('"ask_first"' in ev for ev in events)


async def test_a_rewrite_that_still_has_a_rule_keeps_the_first_reply(monkeypatch):
    still_a_rule = _STEP2 + "\nShall I save it?"
    agent = _RewriteAgent(reply=still_a_rule)

    events, built = await _turn(monkeypatch, _FIRST, _STEP2, agent=agent)

    assert len(agent.calls) == 1
    assert _done_message(events) == _STEP2
    assert built == []
    assert not _has_card(events)


async def test_a_failed_rewrite_keeps_the_first_reply(monkeypatch):
    agent = _RewriteAgent(error=RuntimeError("model unavailable"))

    events, built = await _turn(monkeypatch, _FIRST, _STEP2, agent=agent)

    assert len(agent.calls) == 1
    assert _done_message(events) == _STEP2
    assert built == []
    assert not _has_card(events)


async def test_a_first_edit_reply_without_a_rule_is_not_rewritten(monkeypatch):
    agent = _RewriteAgent(reply="unused")

    events, _built = await _turn(monkeypatch, _FIRST, _STEP1, agent=agent)

    assert agent.calls == []
    assert _done_message(events) == _STEP1


async def test_an_approved_step2_reply_is_not_rewritten(monkeypatch):
    agent = _RewriteAgent(reply="unused")

    events, built = await _turn(
        monkeypatch,
        [*_FIRST, {"role": "assistant", "content": _STEP1}, {"role": "user", "content": "1"}],
        _STEP2,
        agent=agent,
    )

    assert agent.calls == []
    assert built == [_STEP2]
    assert _has_card(events)


async def test_a_new_check_reply_with_a_rule_is_not_rewritten(monkeypatch):
    agent = _RewriteAgent(reply="unused")

    events, built = await _turn(
        monkeypatch,
        [{"role": "user", "content": "Repositories must be private"}],
        _STEP2,
        scope={"case_type": "check_authoring"},
        agent=agent,
    )

    assert agent.calls == []
    assert built == [_STEP2]
    assert _has_card(events)


async def test_the_step1_heading_is_dropped_from_an_edit_reply(monkeypatch):
    events, _built = await _turn(
        monkeypatch, _FIRST, f"{_STEP1}\n\nStep 1 — confirm the change",
    )

    assert _done_message(events) == _STEP1


async def test_a_new_check_reply_keeps_its_text(monkeypatch):
    reply = f"{_STEP2}\n\nStep 1 — confirm the change"

    events, _built = await _turn(
        monkeypatch,
        [{"role": "user", "content": "Repositories must be private"}],
        reply,
        scope={"case_type": "check_authoring"},
    )

    assert _done_message(events) == reply


# ── Streaming of check edit replies ─────────────────────────────────


class _StreamAgent:
    """Streams ``message`` as ChatResponse JSON text in a few chunks."""

    def __init__(self, message):
        self._json = json.dumps({"message": message})

    async def astream(self, _input, stream_mode):
        step = max(1, len(self._json) // 4)
        for i in range(0, len(self._json), step):
            block = {"type": "text", "text": self._json[i:i + step]}
            yield SimpleNamespace(type="AIMessageChunk", content_blocks=[block]), {}


async def _streamed_turn(monkeypatch, messages, reply, scope=_EDIT_SCOPE):
    """Runs stream_chat through the real _yield_chunks; returns the events."""

    async def _fake_build_agent(token, scope, *, user_sub="", backstage_token=None, edit_phase=None):
        return _StreamAgent(reply), [], {}

    async def _fake_confirmation(message, scope, *, user_sub, backstage_token):
        return None

    monkeypatch.setattr(orchestrator, "_build_agent", _fake_build_agent)
    monkeypatch.setattr(orchestrator, "build_confirmation", _fake_confirmation)
    return [
        ev
        async for ev in orchestrator.stream_chat(
            messages=messages, token="t", user_sub="u", scope=scope, backstage_token="b",
        )
    ]


def _chunks(events):
    return [ev for ev in events if '"message_chunk"' in ev]


async def test_an_edit_reply_waiting_for_yes_is_not_streamed(monkeypatch):
    events = await _streamed_turn(monkeypatch, _FIRST, _STEP1)

    assert _chunks(events) == []
    assert _done_message(events) == _STEP1


async def test_a_rewritten_edit_reply_never_shows_the_first_draft(monkeypatch):
    # The model wrote the rule; only the rewritten question may reach the user.
    agent = _StreamAgent(_STEP2)
    rewrite = _RewriteAgent(reply=_STEP1)
    agent.ainvoke = rewrite.ainvoke

    async def _fake_build_agent(token, scope, *, user_sub="", backstage_token=None, edit_phase=None):
        return agent, [], {}

    monkeypatch.setattr(orchestrator, "_build_agent", _fake_build_agent)
    events = [
        ev
        async for ev in orchestrator.stream_chat(
            messages=_FIRST, token="t", user_sub="u", scope=_EDIT_SCOPE, backstage_token="b",
        )
    ]

    assert _chunks(events) == []
    assert "```" not in "".join(events)
    assert _done_message(events) == _STEP1


async def test_an_approved_edit_reply_still_streams(monkeypatch):
    events = await _streamed_turn(
        monkeypatch,
        [*_FIRST, {"role": "assistant", "content": _STEP1}, {"role": "user", "content": "yes"}],
        _STEP2,
    )

    assert _chunks(events)
    assert _done_message(events) == _STEP2


@pytest.mark.parametrize("scope", [
    pytest.param({"case_type": "check_authoring"}, id="new check"),
    pytest.param({"case_type": "build_failure"}, id="build failure"),
    pytest.param({"case_type": "runtime_debug"}, id="runtime debug"),
    pytest.param(None, id="no scope"),
])
async def test_other_chats_still_stream(monkeypatch, scope):
    reply = "The build failed because a dependency is missing."

    events = await _streamed_turn(monkeypatch, [{"role": "user", "content": "Why?"}], reply, scope=scope)

    assert "".join(json.loads(ev)["content"] for ev in _chunks(events)) == reply
    assert _done_message(events) == reply


# ── A2UI answer buttons ─────────────────────────────────────────────


def _a2ui(events):
    return [json.loads(ev) for ev in events if '"type":"a2ui"' in ev]


def _button_messages(event):
    components = event["messages"][0]["createSurface"]["components"]
    return [c["action"]["event"]["userMessage"] for c in components if c["component"] == "Button"]


async def test_an_edit_question_gets_yes_and_no_buttons_before_done(monkeypatch):
    events, _built = await _turn(monkeypatch, _FIRST, _STEP1)

    (event,) = _a2ui(events)
    assert _button_messages(event) == ["yes", "no"]
    assert '"done"' in events[-1]


async def test_an_edit_question_with_two_choices_gets_a_button_per_choice(monkeypatch):
    reply = (
        "**Please confirm:**\n"
        "1. **Proposed rule:** `a` `lessThanInclusive` `60` — 60 passes\n"
        "2. **Proposed rule:** `a` `lessThan` `60` — 60 fails\n\n"
        "Reply with 1 or 2?"
    )

    events, _built = await _turn(monkeypatch, _FIRST, reply)

    (event,) = _a2ui(events)
    assert _button_messages(event) == ["1", "2", "no"]


async def test_an_edit_reply_that_still_has_a_rule_gets_no_buttons(monkeypatch):
    # The rewrite failed, so the first reply (with a rule) is kept.
    events, _built = await _turn(
        monkeypatch, _FIRST, _STEP2, agent=_RewriteAgent(error=RuntimeError("down")),
    )

    assert _a2ui(events) == []


async def test_an_approved_edit_gets_the_card_and_no_buttons(monkeypatch):
    events, _built = await _turn(
        monkeypatch,
        [*_FIRST, {"role": "assistant", "content": _STEP1}, {"role": "user", "content": "yes"}],
        _STEP2,
    )

    assert _has_card(events)
    assert _a2ui(events) == []


@pytest.mark.parametrize("scope", [
    pytest.param({"case_type": "check_authoring"}, id="new check"),
    pytest.param({"case_type": "build_failure"}, id="build failure"),
    pytest.param({"case_type": "runtime_debug"}, id="runtime debug"),
    pytest.param(None, id="no scope"),
])
async def test_other_chats_get_no_buttons(monkeypatch, scope):
    events, _built = await _turn(
        monkeypatch,
        [{"role": "user", "content": "Is it OK?"}],
        "Shall I look at the logs?",
        scope=scope,
    )

    assert _a2ui(events) == []
