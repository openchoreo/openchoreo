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
from src.agent.dry_run_view import DryRun
from src.agent.orchestrator import _stamp_current_time
from src.agent.stream_parser import ChatResponseParser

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


async def _turn(
    monkeypatch, messages, reply, scope=_EDIT_SCOPE, agent=None, seen=None, card=None,
    dry_run=None,
):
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
        if dry_run is not None:
            _kwargs["dry_runs"].append(dry_run)
        if card is None:
            parser.set_message(reply)
        else:
            parser.push(json.dumps({"message": reply, "card": card}))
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


# The 2026-11-13 live test: after "No, keep it" the reply asked an open
# question, got Yes / No buttons, and the user's "yes" skipped to Step 2.
_OPEN_QUESTION = (
    "**Current rule:** `githubBranchProtected` `equal` `true` AND "
    "`githubRequiredApprovingReviewCount` `greaterThanInclusive` `3` — passes when the branch "
    "is protected and requires 3 or more approving reviews.\n\n"
    "**What I understood:** You rejected changing the required approvals from 3 to 2. Tell me "
    "exactly what change you want instead: a different number, more than N, or removing the "
    "approvals condition?"
)
# Options in words, with no "Proposed rule:" line.
_WORDED_OPTIONS = (
    "I'm not sure which option you're confirming. Do you mean:\n"
    "1. Change the required approving reviews from 3 to 2 (so 2 or more approvals pass),\n"
    "2. Require more than 2 approvals (so 3 or more approvals pass), or\n"
    "3. Remove the approvals requirement entirely?\n\n"
    "Reply with 1, 2 or 3."
)


@pytest.mark.parametrize("step1", [_OPEN_QUESTION, _WORDED_OPTIONS], ids=["open", "worded"])
@pytest.mark.parametrize("answer", ["yes", "ok", "1"])
def test_an_approval_of_a_reply_that_proposes_no_rule_is_not_step2(step1, answer):
    assert _phase(step1, answer) == "propose"


@pytest.mark.parametrize("step1", [
    "Shall I change it to `githubVisibility in [\"private\",\"internal\"]`?",
    "You want 60. Shall I make it `githubDaysSinceLastPush` `lessThanInclusive` `60`?",
], ids=["one span", "three spans"])
def test_a_proposal_without_the_label_can_still_be_approved(step1):
    # Without this, "yes" to such a reply would be asked again and again.
    assert _phase(step1, "yes") == "apply"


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


async def test_an_approved_edit_reply_is_sent_whole(monkeypatch):
    # Every check authoring reply is shown as a card once complete.
    events = await _streamed_turn(
        monkeypatch,
        [*_FIRST, {"role": "assistant", "content": _STEP1}, {"role": "user", "content": "yes"}],
        _STEP2,
    )

    assert _chunks(events) == []
    assert _done_message(events) == _STEP2


async def test_a_new_check_reply_is_sent_whole(monkeypatch):
    reply = "Which entity kind should this check run on?"

    events = await _streamed_turn(
        monkeypatch, [{"role": "user", "content": "Why?"}], reply,
        scope={"case_type": "check_authoring"},
    )

    assert _chunks(events) == []
    assert _done_message(events) == reply


@pytest.mark.parametrize("scope", [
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


def _components(event):
    return event["messages"][0]["createSurface"]["components"]


def _questions(events):
    """The a2ui events that answer an edit question (not the save card)."""
    return [e for e in _a2ui(events) if _components(e)[0]["component"] != "SaveCard"]


def _save_cards(events):
    return [e for e in _a2ui(events) if _components(e)[0]["component"] == "SaveCard"]


def _button_messages(event):
    """What each clickable part sends: option tiles first, then buttons."""
    components = _components(event)
    return [
        c["action"]["event"]["userMessage"]
        for kind in ("OptionTile", "Button")
        for c in components
        if c["component"] == kind
    ]


async def test_an_edit_question_gets_yes_and_no_buttons_before_done(monkeypatch):
    events, _built = await _turn(monkeypatch, _FIRST, _STEP1)

    (event,) = _a2ui(events)
    assert _button_messages(event) == ["yes", "no"]
    assert '"done"' in events[-1]


_TWO_CHOICES = (
    "**Please confirm:**\n"
    "1. **Proposed rule:** `githubDaysSinceLastPush` `lessThanInclusive` `60` — 60 passes\n"
    "2. **Proposed rule:** `githubDaysSinceLastPush` `lessThan` `60` — 60 fails\n\n"
    "Reply with 1 or 2."
)


async def test_two_choices_get_a_change_card_with_an_option_tile_each(monkeypatch):
    # No "?" in the reply: the 2026-11-12 live test showed no buttons for it.
    events, _built = await _turn(monkeypatch, _FIRST, _TWO_CHOICES)

    (event,) = _a2ui(events)
    root = _components(event)[0]
    assert root["component"] == "ChangeCard"
    assert root["footer"] == ["option_1", "option_2", "no"]
    assert _button_messages(event) == ["1", "2", "no"]


async def test_one_proposal_gets_a_change_card_with_yes_and_no(monkeypatch):
    reply = (
        "**Proposed rule:** `githubDaysSinceLastPush` `lessThanInclusive` `60` — 60 or less\n\n"
        "Shall I change it to that?"
    )

    events, _built = await _turn(
        monkeypatch, _FIRST, reply, scope={**_EDIT_SCOPE, "check_name": "Recent push"},
    )

    (event,) = _a2ui(events)
    by_id = {c["id"]: c for c in _components(event)}
    root = by_id["root"]
    assert (root["component"], root["subtitle"]) == ("ChangeCard", "Recent push")
    (change,) = [by_id[i] for i in root["changes"]]
    assert (change["before"], change["after"]) == ("30 or less", "60 or less")
    assert _button_messages(event) == ["yes", "no"]


async def test_choices_the_card_can_not_show_still_get_choice_buttons(monkeypatch):
    reply = (
        "1. **Proposed rule:** `a` `lessThanInclusive` `60` AND (`b` `equal` `1` OR `c` `equal` `2`)\n"
        "2. **Proposed rule:** `a` `lessThan` `60`\n\n"
        "Reply with 1 or 2."
    )

    events, _built = await _turn(monkeypatch, _FIRST, reply)

    (event,) = _a2ui(events)
    assert _components(event)[0]["component"] == "Row"
    assert _button_messages(event) == ["1", "2", "no"]


@pytest.mark.parametrize(("reply", "title"), [
    (_OPEN_QUESTION, "What should change?"),
    (_WORDED_OPTIONS, "Which change do you mean?"),
], ids=["open", "worded"])
async def test_an_edit_reply_that_proposes_no_rule_gets_an_ask_card(monkeypatch, reply, title):
    events, _built = await _turn(
        monkeypatch, _FIRST, reply, scope={**_EDIT_SCOPE, "check_name": "Recent push"},
    )

    (event,) = _questions(events)
    root = _components(event)[0]
    assert (root["component"], root["title"], root["subtitle"]) == ("AskCard", title, "Recent push")
    # Nothing to say yes to: no Yes / No, only "keep the rule".
    assert _button_messages(event) == ["Keep the rule as it is"]


_BRANCH_SCOPE = {
    **_EDIT_SCOPE,
    "current_rule": json.dumps({"all": [
        {"fact": "githubBranchProtected", "operator": "equal", "value": True},
        {"fact": "githubRequiredApprovingReviewCount", "operator": "greaterThanInclusive",
         "value": 3},
    ]}),
}
_MAKE_IT_2 = (
    "**What I understood:** You want the required approvals changed from 3 to 2. Should exactly "
    "2 approvals still pass?\n\n"
    "1. **Proposed rule:** `githubBranchProtected` `equal` `true` AND "
    "`githubRequiredApprovingReviewCount` `greaterThanInclusive` `2` — 2 or more\n"
    "2. **Proposed rule:** `githubBranchProtected` `equal` `true` AND "
    "`githubRequiredApprovingReviewCount` `greaterThan` `2` — more than 2"
)


async def test_no_keep_it_then_yes_as_in_the_live_test(monkeypatch):
    # 2026-11-13: "make it 2" → change card → "No, keep it" (sends "no").
    chat = [
        {"role": "user", "content": "make it 2"},
        {"role": "assistant", "content": _MAKE_IT_2},
        {"role": "user", "content": "no"},
    ]
    seen = {}

    events, built = await _turn(monkeypatch, chat, _OPEN_QUESTION, scope=_BRANCH_SCOPE, seen=seen)

    assert seen["edit_phase"] == "propose"  # no tools, nothing saved
    assert built == [] and not _has_card(events)
    (event,) = _questions(events)
    by_id = {c["id"]: c for c in _components(event)}
    assert by_id["root"]["title"] == "What should change?"
    assert [by_id[i]["value"] for i in by_id["root"]["current"]] == ["Yes", "3 or more"]
    assert [by_id[i]["kind"] for i in by_id["root"]["editors"]] == ["choice", "number"]
    assert _button_messages(event) == ["Keep the rule as it is"]  # no "Yes, change it"

    # Then the user typed "yes": before the fix this went to the save step.
    chat += [{"role": "assistant", "content": _OPEN_QUESTION}, {"role": "user", "content": "yes"}]

    events, built = await _turn(monkeypatch, chat, _WORDED_OPTIONS, scope=_BRANCH_SCOPE, seen=seen)

    assert seen["edit_phase"] == "propose"
    assert seen["messages"][-1]["content"].endswith(orchestrator._NOT_APPROVED_NOTE)
    assert built == [] and not _has_card(events)
    (event,) = _questions(events)
    assert _components(event)[0]["title"] == "Which change do you mean?"


_BRANCH = "`githubBranchProtected` `equal` `true` AND "
# The reply after "make it 5" → "no", 2026-11-13: option 4 also removes the
# branch protection, so the choices differ in two conditions.
_UNCLEAR_CHOICES = (
    "**What I understood:** your earlier “no” rejected my two readings of “make it 5”. Please "
    "tell me which of these you actually want (reply with the number):\n\n"
    f"1. **Proposed rule:** {_BRANCH}`githubRequiredApprovingReviewCount` "
    "`greaterThanInclusive` `5` — 5 or more\n"
    f"2. **Proposed rule:** {_BRANCH}`githubRequiredApprovingReviewCount` `greaterThan` `5` — "
    "more than 5\n"
    f"3. **Proposed rule:** {_BRANCH}`githubRequiredApprovingReviewCount` `equal` `5` — exactly 5\n"
    "4. **Proposed rule:** `githubRequiredApprovingReviewCount` `greaterThanInclusive` `5` — "
    "no branch protection"
)


async def test_unclear_choices_get_the_input_card_instead(monkeypatch):
    chat = [{"role": "user", "content": "make it 5"}]

    events, _built = await _turn(monkeypatch, chat, _UNCLEAR_CHOICES, scope=_BRANCH_SCOPE)

    (event,) = _questions(events)
    by_id = {c["id"]: c for c in _components(event)}
    root = by_id["root"]
    assert (root["component"], root["title"]) == ("AskCard", "What should change?")
    # The lead-in to the hidden list is left out, and it starts with a capital.
    assert root["summary"] == "Your earlier “no” rejected my two readings of “make it 5”."
    assert [by_id[i]["kind"] for i in root["editors"]] == ["choice", "number"]
    assert _button_messages(event) == ["Keep the rule as it is"]


@pytest.mark.parametrize(("step1", "phase"), [(_UNCLEAR_CHOICES, "propose"), (_MAKE_IT_2, "apply")])
def test_a_number_picks_a_choice_only_when_the_choices_were_shown(step1, phase):
    # After _UNCLEAR_CHOICES the user saw the input card, not the choices.
    messages = [
        {"role": "user", "content": "make it 5"},
        {"role": "assistant", "content": step1},
        {"role": "user", "content": "2"},
    ]
    assert orchestrator._edit_phase(messages, _BRANCH_SCOPE) == phase


async def test_clear_choices_still_get_tiles_and_keep_the_current_rule(monkeypatch):
    chat = [{"role": "user", "content": "make it 2"}]

    events, _built = await _turn(monkeypatch, chat, _MAKE_IT_2, scope=_BRANCH_SCOPE)

    (event,) = _questions(events)
    by_id = {c["id"]: c for c in _components(event)}
    assert by_id["root"]["component"] == "ChangeCard"
    assert [by_id[i]["value"] for i in by_id["root"]["footer"][:2]] == ["2 or more", "More than 2"]
    assert by_id["no_label"]["text"] == "Keep the current rule"
    assert _button_messages(event) == ["1", "2", "no"]


async def test_an_ask_card_only_comes_with_an_edit(monkeypatch):
    # A new check has no saved rule to edit: its reply gets the message card.
    events, _built = await _turn(
        monkeypatch, _FIRST, _WORDED_OPTIONS, scope={"case_type": "check_authoring"},
    )

    assert [_components(e)[0]["component"] for e in _questions(events)] == ["MessageCard"]


async def test_a_closing_reply_gets_its_text_in_a_message_card(monkeypatch):
    reply = "**What I understood:** You want to keep the rule as it is. Nothing changes."

    events, _built = await _turn(monkeypatch, _FIRST, reply)

    (event,) = _questions(events)
    (card,) = _components(event)
    assert (card["component"], card["text"]) == ("MessageCard", reply)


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
    assert _questions(events) == []
    # The same card again as an A2UI SaveCard, right after it, unchanged.
    (save,) = _save_cards(events)
    types = [json.loads(ev)["type"] for ev in events]
    assert types[types.index("confirmation_required") + 1] == "a2ui"
    root = _components(save)[0]
    card = next(json.loads(ev) for ev in events if '"confirmation_required"' in ev)
    assert root["card"] == {k: v for k, v in card.items() if k != "type"}
    # The reply has no words besides the rule: nothing to show above it.
    assert "note" not in root


async def test_a_tested_edit_shows_the_test_summary_in_the_save_card(monkeypatch):
    tested = "**Tested on** `component:default/order-api`\n- Dry-run result: **Passed**"

    events, _built = await _turn(
        monkeypatch,
        [*_FIRST, {"role": "assistant", "content": _STEP1}, {"role": "user", "content": "yes"}],
        f"{tested}\n\n{_STEP2}",
    )

    (save,) = _save_cards(events)
    assert _components(save)[0]["note"] == tested


@pytest.mark.parametrize("scope", [
    pytest.param({"case_type": "build_failure"}, id="build failure"),
    pytest.param({"case_type": "runtime_debug"}, id="runtime debug"),
    pytest.param(None, id="no scope"),
])
async def test_other_chats_get_no_cards(monkeypatch, scope):
    events, _built = await _turn(
        monkeypatch,
        [{"role": "user", "content": "Is it OK?"}],
        "Shall I look at the logs?",
        scope=scope,
    )

    # (The fake save step returns a card for any chat; _questions skips it.)
    assert _questions(events) == []


_MODEL_CARD = {
    "title": "Which entity kind?",
    "summary": "Which kind of entity should this check run on?",
    "choices": [
        {"label": "Components", "message": "Run it on Components"},
        {"label": "APIs", "message": "Run it on APIs"},
    ],
}


async def test_a_check_authoring_reply_is_shown_as_the_card_the_model_filled(monkeypatch):
    events, _built = await _turn(
        monkeypatch,
        [{"role": "user", "content": "check the readme"}],
        "Which entity kind should this check run on? Components or APIs?",
        scope={"case_type": "check_authoring"},
        card=_MODEL_CARD,
    )

    (event,) = _questions(events)
    root = _components(event)[0]
    assert (root["component"], root["title"]) == ("ReplyCard", "Which entity kind?")
    pick_messages = [
        c["action"]["event"]["userMessage"] for c in _components(event) if c["component"] == "PickRow"
    ]
    assert pick_messages == ["Run it on Components", "Run it on APIs"]


@pytest.mark.parametrize(("reply", "card", "logged"), [
    ("Which entity kind should this check run on?", _MODEL_CARD,
     "Reply shown as ReplyCard (the model's card: no code card read the reply)"),
    ("Which entity kind should this check run on?", None,
     "Reply shown as MessageCard (no code card read the reply, the model's card unusable)"),
    ("No available fact measures README content, so I can't build this check yet.", _MODEL_CARD,
     "Reply shown as NoticeCard"),
], ids=["model card", "message card", "notice card"])
async def test_the_log_names_the_card_each_reply_got(monkeypatch, caplog, reply, card, logged):
    caplog.set_level("INFO", logger="src.agent.orchestrator")

    await _turn(
        monkeypatch, [{"role": "user", "content": "check the readme"}], reply,
        scope={"case_type": "check_authoring"}, card=card,
    )

    assert logged in [r.getMessage() for r in caplog.records]


async def test_without_the_model_s_card_the_reply_gets_the_message_card(monkeypatch):
    events, _built = await _turn(
        monkeypatch,
        [{"role": "user", "content": "check the readme"}],
        "Which entity kind should this check run on?",
        scope={"case_type": "check_authoring"},
        card={"title": "", "summary": ""},
    )

    (event,) = _questions(events)
    assert _components(event)[0]["component"] == "MessageCard"


async def test_cards_built_by_code_come_before_the_model_s_card(monkeypatch):
    # An edit question: the change card, built from the exact rules, wins.
    events, _built = await _turn(monkeypatch, _FIRST, _MAKE_IT_2, scope=_BRANCH_SCOPE, card=_MODEL_CARD)

    (event,) = _questions(events)
    assert _components(event)[0]["component"] == "ChangeCard"


async def test_a_rewritten_reply_drops_the_card_of_the_first_draft(monkeypatch):
    # The first draft had a rule; the rewrite is a reply no code card reads,
    # so only dropping the draft's card keeps it from showing.
    events, _built = await _turn(
        monkeypatch, _FIRST, _STEP2,
        agent=_RewriteAgent(reply="Which value did you mean for the approvals?"),
        scope=_BRANCH_SCOPE, card=_MODEL_CARD,
    )

    (event,) = _questions(events)
    assert _components(event)[0]["component"] == "MessageCard"


@pytest.mark.parametrize("scope", [
    pytest.param({"case_type": "build_failure"}, id="build failure"),
    pytest.param(None, id="no scope"),
])
async def test_other_chats_never_show_a_card_the_model_filled(monkeypatch, scope):
    events, _built = await _turn(
        monkeypatch, [{"role": "user", "content": "Why?"}], "Because.", scope=scope,
        card=_MODEL_CARD,
    )

    assert _questions(events) == []


async def test_a_new_check_question_gets_a_message_card_without_buttons(monkeypatch):
    events, _built = await _turn(
        monkeypatch,
        [{"role": "user", "content": "Is it OK?"}],
        "Shall I look at the logs?",
        scope={"case_type": "check_authoring"},
    )

    (event,) = _questions(events)
    assert _components(event)[0]["component"] == "MessageCard"
    assert _button_messages(event) == []


async def test_a_no_fact_reply_in_a_check_chat_gets_a_notice_card(monkeypatch):
    reply = (
        "No available fact measures whether a README file exists, so I can't build this check "
        "yet. The closest facts are `githubHasCodeowners` (whether a CODEOWNERS file exists)."
    )
    scope = {
        "case_type": "check_authoring",
        "available_fact_retrievers": [{"id": "r", "facts": [{"name": "githubHasCodeowners"}]}],
    }

    events, _built = await _turn(
        monkeypatch, [{"role": "user", "content": "check the readme"}], reply, scope=scope,
    )

    (event,) = _questions(events)
    assert _components(event)[0]["component"] == "NoticeCard"
    assert _done_message(events) == reply


async def test_the_same_reply_outside_check_authoring_gets_no_card(monkeypatch):
    reply = "No available fact measures x, so I can't build this check yet."

    events, _built = await _turn(
        monkeypatch, [{"role": "user", "content": "?"}], reply, scope={"case_type": "build_failure"},
    )

    assert _questions(events) == []


# ── Testing an edit on a component ───────────────────────────────────


@pytest.mark.parametrize("answer", [
    "test it on order-api",
    "dry run on component:default/order-api",
    "Can you try it on order-api?",
    "run it against payments-api please",
    "test the rule on `order-api`",
])
def test_a_test_request_is_its_own_step(answer):
    assert _phase(_STEP2, answer) == "test"


def test_a_test_request_as_the_first_message_tests_the_saved_rule():
    assert orchestrator._edit_phase(
        [{"role": "user", "content": "test it on order-api"}], _EDIT_SCOPE,
    ) == "test"


@pytest.mark.parametrize("answer", [
    "test it with 70 instead",
    "make it 70 and test it on order-api",
    "test it on order-api and make it 70",
    "test it",
])
def test_a_change_with_a_test_is_confirmed_first(answer):
    assert _phase(_STEP2, answer) == "propose"


_BRANCH_RULE = _BRANCH_SCOPE["current_rule"]


class _DryRunAgent:
    """Calls dry_run_check — its arguments streamed in two pieces, as the
    model sends them — gets ``result``, then answers ``message``."""

    def __init__(self, message, result):
        self._message = message
        self._result = result
        self.inputs = []

    async def astream(self, agent_input, stream_mode):
        self.inputs.append(agent_input)
        args = json.dumps({
            "entityRef": "component:default/order-api",
            "check": {"name": "n", "description": "", "factIds": ["r"],
                      "rule": {"conditions": _BRANCH_RULE}},
        })
        half = len(args) // 2
        for piece, call_id, name in ((args[:half], "call_1", "dry_run_check"), (args[half:], None, None)):
            yield SimpleNamespace(type="AIMessageChunk", content_blocks=[], tool_call_chunks=[
                {"index": 0, "id": call_id, "name": name, "args": piece},
            ]), {}
        yield SimpleNamespace(
            type="tool", name="dry_run_check", tool_call_id="call_1",
            content=[{"type": "text", "text": json.dumps(self._result)}],
        ), {}
        yield SimpleNamespace(type="AIMessageChunk", content_blocks=[
            {"type": "text", "text": json.dumps({"message": self._message})},
        ]), {}


async def test_a_test_request_after_the_save_card_shows_the_test_card(monkeypatch):
    agent = _DryRunAgent("order-api doesn't meet the rule: it has 1 approval.", {
        "status": "failed", "passed": False, "summary": "…", "reasons": [],
        "factValues": {"githubBranchProtected": True, "githubRequiredApprovingReviewCount": 1},
    })
    seen, built = {}, []

    async def _fake_build_agent(token, scope, *, user_sub="", backstage_token=None, edit_phase=None):
        seen["edit_phase"] = edit_phase
        return agent, [], {}

    async def _fake_confirmation(message, scope, *, user_sub, backstage_token):
        built.append(message)
        return _CARD

    monkeypatch.setattr(orchestrator, "_build_agent", _fake_build_agent)
    monkeypatch.setattr(orchestrator, "build_confirmation", _fake_confirmation)
    chat = [
        {"role": "user", "content": "make it 2"},
        {"role": "assistant", "content": _MAKE_IT_2},
        {"role": "user", "content": "1"},
        {"role": "assistant", "content": _STEP2},
        {"role": "user", "content": "test it on order-api"},
    ]

    events = [
        ev async for ev in orchestrator.stream_chat(
            messages=chat, token="t", user_sub="u", scope=_BRANCH_SCOPE, backstage_token="b",
        )
    ]

    assert seen["edit_phase"] == "test"
    assert agent.inputs[0]["messages"][-1]["content"].endswith(orchestrator._TEST_NOTE)
    assert built == [] and not _has_card(events)  # a test saves nothing
    (event,) = _questions(events)
    by_id = {c["id"]: c for c in _components(event)}
    root = by_id["root"]
    assert (root["component"], root["status"], root["title"], root["subtitle"]) == (
        "TestCard", "failed", "order-api", "Component",
    )
    assert root["summary"] == "order-api doesn't meet this rule."
    needs, has = [by_id[i] for i in root["sections"]]
    assert needs["label"] == "What the rule needs"
    assert [(by_id[i]["label"], by_id[i]["value"]) for i in has["lines"]] == [
        ("Branch protected", "Yes"), ("Required approving review count", "1"),
    ]


async def test_a_tested_edit_keeps_its_save_card(monkeypatch):
    # A second card would replace the save card in the drawer.
    events, _built = await _turn(
        monkeypatch,
        [*_FIRST, {"role": "assistant", "content": _STEP1}, {"role": "user", "content": "yes"}],
        _STEP2,
        dry_run=DryRun(status="passed", entity_ref="component:default/order-api"),
    )

    assert len(_save_cards(events)) == 1
    assert _questions(events) == []


# ── A check tool that failed ─────────────────────────────────────────


class _ToolsAgent:
    """Gets each (tool, status, text) result in turn, then answers ``message``."""

    def __init__(self, message, results):
        self._message = message
        self._results = results

    async def astream(self, agent_input, stream_mode):
        for i, (tool, status, text) in enumerate(self._results):
            yield SimpleNamespace(
                type="tool", name=tool, status=status, tool_call_id=f"call_{i}",
                content=[{"type": "text", "text": text}],
            ), {}
        yield SimpleNamespace(type="AIMessageChunk", content_blocks=[
            {"type": "text", "text": json.dumps({"message": self._message})},
        ]), {}


async def _tools_turn(monkeypatch, results, reply="I couldn't test it.", confirmation=None):
    async def _fake_build_agent(token, scope, *, user_sub="", backstage_token=None, edit_phase=None):
        return _ToolsAgent(reply, results), [], {}

    async def _fake_confirmation(message, scope, *, user_sub, backstage_token):
        return confirmation

    monkeypatch.setattr(orchestrator, "_build_agent", _fake_build_agent)
    monkeypatch.setattr(orchestrator, "build_confirmation", _fake_confirmation)
    return [
        ev async for ev in orchestrator.stream_chat(
            messages=[{"role": "user", "content": "check it on order-apx"}], token="t",
            user_sub="u", scope={"case_type": "check_authoring"}, backstage_token="b",
        )
    ]


_NO_ENTITY = ("dry_run_check", "error", "Error: No entity component:default/order-apx in the catalog.")


async def test_a_turn_whose_last_tool_failed_gets_the_problem_card(monkeypatch):
    events = await _tools_turn(monkeypatch, [_NO_ENTITY])

    (event,) = _questions(events)
    root = _components(event)[0]
    assert (root["component"], root["tone"], root["title"], root["summary"]) == (
        "NoticeCard", "warn", "Couldn't test the check",
        "order-apx isn't in the catalog. Check the component's name.",
    )


async def test_an_error_the_model_got_past_gets_no_problem_card(monkeypatch):
    events = await _tools_turn(monkeypatch, [_NO_ENTITY, ("list_checks", "success", "[]")])

    (event,) = _questions(events)
    assert _components(event)[0]["component"] == "MessageCard"


async def test_a_drafted_check_keeps_its_save_card_after_a_failed_test(monkeypatch):
    events = await _tools_turn(
        monkeypatch, [_NO_ENTITY], reply=_STEP2, confirmation=_CARD,
    )

    assert len(_save_cards(events)) == 1
    assert _questions(events) == []


class _StepsAgent:
    """Runs each ("tool", name) call and sends each ("text", piece) of its answer, in turn."""

    def __init__(self, steps):
        self._steps = steps

    async def astream(self, _input, **_kwargs):
        for i, (kind, value) in enumerate(self._steps):
            if kind == "tool":
                yield SimpleNamespace(type="AIMessageChunk", content_blocks=[
                    {"type": "tool_call_chunk", "name": value, "args": "", "index": 0, "id": f"call_{i}"},
                ]), {}
                yield SimpleNamespace(
                    type="tool", name=value, status="success", tool_call_id=f"call_{i}",
                    content=[{"type": "text", "text": "{}"}],
                ), {}
            else:
                yield SimpleNamespace(type="AIMessageChunk", content_blocks=[
                    {"type": "text", "text": value},
                ]), {}


async def _labels(steps, *, stream_text):
    """The working labels a turn sends, in order."""
    events = [
        json.loads(ev)
        async for ev in orchestrator._yield_chunks(
            _StepsAgent(steps), [], ChatResponseParser(), stream_text=stream_text,
        )
    ]
    return [ev["activeForm"] for ev in events if ev["type"] == "tool_call"]


_ANSWER = json.dumps({"message": "Done."})


def test_check_tools_get_plain_labels():
    assert orchestrator._active_form("validate_check") == "Checking the rule"
    assert orchestrator._active_form("dry_run_check") == "Testing the check"
    # Other tools are still named from their own names.
    assert orchestrator._active_form("list_components") == "Listing components"


async def test_a_held_back_reply_says_when_the_model_starts_writing():
    steps = [("tool", "validate_check"), ("text", _ANSWER[:6]), ("text", _ANSWER[6:])]

    assert await _labels(steps, stream_text=False) == ["Checking the rule", "Writing the reply"]


async def test_writing_is_said_again_after_a_tool_in_between():
    steps = [("text", "{"), ("tool", "dry_run_check"), ("text", _ANSWER[1:])]

    assert await _labels(steps, stream_text=False) == [
        "Writing the reply", "Testing the check", "Writing the reply",
    ]


async def test_a_streamed_reply_gets_no_writing_label():
    # The drawer shows the streamed text itself.
    steps = [("tool", "validate_check"), ("text", _ANSWER)]

    assert await _labels(steps, stream_text=True) == ["Checking the rule"]


async def test_a_dry_run_result_is_sent_as_soon_as_it_comes_back(monkeypatch):
    result = json.dumps({"status": "failed", "reasons": [], "factValues": {"githubBranchProtected": False}})

    events = [json.loads(ev) for ev in await _tools_turn(monkeypatch, [("dry_run_check", "success", result)])]

    kinds = [ev.get("tool", ev["type"]) for ev in events]
    # Before the model even starts writing the reply.
    assert kinds.index("dry_run_result") < kinds.index("write_reply") < kinds.index("done")
    assert events[kinds.index("dry_run_result")]["status"] == "failed"
