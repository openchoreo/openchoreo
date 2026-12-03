# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Tests for branching on the drawer button a message came from."""

import json

import pytest
from pydantic import ValidationError

from src.agent import a2ui, builder, chat_stream, check_authoring, orchestrator
from src.agent.reply_view import Pick
from src.agent.rule_view import change_view, flat_conditions
from src.agent.user_action import CONTEXT_VALUE_MAX, for_model
from src.api.agent_routes import ChatMessage, ChatRequest
from tests.clicks import click_choice, click_yes

_ONE = "Proposed rule: `githubDaysSinceLastPush lessThanInclusive 60`. Shall I change it to that?"
_TWO = (
    "1. **Proposed rule:** `githubDaysSinceLastPush` `lessThanInclusive` `60` — 60 passes\n"
    "2. **Proposed rule:** `githubDaysSinceLastPush` `lessThan` `60` — 60 fails\n\n"
    "Reply with 1 or 2."
)


def _clicked(name, content="", **context):
    action = {"name": name, "context": context} if context else {"name": name}
    return {"role": "user", "content": content, "action": action}


# ── a decision button decides by its action, never by its words ──────


def test_yes_approves_the_one_proposal():
    assert check_authoring._picked_choice(_clicked("confirm_edit", "yes"), _ONE) == 1


@pytest.mark.parametrize("choice", [1, 2, "2"])
def test_a_numbered_proposal_is_picked_by_its_number(choice):
    assert check_authoring._picked_choice(
        _clicked("pick_proposal", "whatever it says", choice=choice), _TWO,
    ) == int(choice)


def test_a_number_that_isnt_a_choice_picks_nothing():
    assert check_authoring._picked_choice(_clicked("pick_proposal", "3", choice=3), _TWO) is None


@pytest.mark.parametrize("name", ["reject_edit", "keep_rule", "test", "skip_test"])
def test_another_button_never_approves_even_if_its_words_would(name):
    assert check_authoring._picked_choice(_clicked(name, "yes"), _ONE) is None


def test_yes_to_two_choices_doesnt_say_which():
    assert check_authoring._picked_choice(_clicked("confirm_edit", "yes"), _TWO) is None


def test_the_test_button_names_its_entity_ref():
    message = _clicked("test", "Test it", entityRef="component:shop/order-api")

    assert check_authoring._test_entity(message) == "component:shop/order-api"


def test_a_button_that_isnt_a_test_is_never_read_as_one():
    # Its words look like a test request, but the button says otherwise.
    assert check_authoring._test_entity(_clicked("reject_edit", "test it on order-api")) is None


def test_skip_the_test_asks_to_save():
    assert check_authoring.asks_to_save(_clicked("skip_test", "Skip the test"))
    assert not check_authoring.asks_to_save(_clicked("reject_edit", "save it"))


def test_explain_this_rule_is_a_discussion_in_an_edit_chat():
    messages = [_clicked("explain_rule", "Explain this rule")]

    scope = {"case_type": "check_authoring", "check_id": "c1", "current_rule": '{"all":[]}'}

    assert check_authoring._edit_phase(messages, scope) == "discuss"


def test_try_the_example_is_the_beginners_example():
    assert check_authoring._picks_example(_clicked("try_example", "Try an example"))


# ── typed text decides nothing ───────────────────────────────────────

_SCOPE = {
    "case_type": "check_authoring",
    "check_id": "c1",
    "current_rule": json.dumps(
        {"all": [{"fact": "githubDaysSinceLastPush", "operator": "lessThanInclusive", "value": 30}]}
    ),
}


# One proposal on its own line, as the prompt asks: shown as the change card.
_CARD_ONE = (
    "**Proposed rule:** `githubDaysSinceLastPush` `lessThanInclusive` `60`\n\n"
    "Shall I change it to that?"
)


def _after(step1, latest):
    return [
        {"role": "user", "content": "Change it to 60"},
        {"role": "assistant", "content": step1},
        latest,
    ]


def _sent(event):
    """What a button's click puts on the message: its name and context."""
    return {k: v for k, v in event.items() if k != "userMessage"}


def _card_events(step1):
    return _events(a2ui.change_card_surface(change_view(step1, _SCOPE), None))


def test_the_tests_clicks_are_the_cards_own():
    # tests/clicks.py stands for the cards' buttons in other tests.
    assert click_yes(_CARD_ONE)["action"] == _sent(_card_events(_CARD_ONE)["yes"])
    assert click_choice(_TWO, 2)["action"] == _sent(_card_events(_TWO)["option_2"])
    assert click_choice(_CARD_ONE, 1)["action"] == _sent(_card_events(_CARD_ONE)["yes"])


@pytest.mark.parametrize(
    ("typed", "step1"),
    [("yes", _CARD_ONE), ("ok, do it", _CARD_ONE), ("1", _CARD_ONE), ("2", _TWO), ("no", _ONE)],
)
def test_a_typed_answer_is_a_new_request(typed, step1):
    messages = _after(step1, {"role": "user", "content": typed})

    assert check_authoring._edit_phase(messages, _SCOPE) == "propose"
    assert check_authoring._picked_proposal(messages) is None


def test_the_answer_box_is_typed_text_too():
    boxed = {"role": "user", "content": "yes", "action": {"name": "type_answer"}}

    assert check_authoring._edit_phase(_after(_CARD_ONE, boxed), _SCOPE) == "propose"


def test_a_clicked_yes_approves_with_its_cards_rule():
    messages = _after(_CARD_ONE, click_yes(_CARD_ONE))

    assert check_authoring._edit_phase(messages, _SCOPE) == "apply"
    assert check_authoring._picked_proposal(messages) == [
        ("githubDaysSinceLastPush", "lessThanInclusive", 60),
    ]


def test_a_clicked_yes_to_a_proposal_code_cant_read_carries_no_rule():
    # Two unlabeled lines: which one is proposed can't be told, so its plain
    # Yes carries no rule, and the approval check asks once more (see the
    # orchestrator's tests).
    step1 = (
        "I could make it `githubDaysSinceLastPush` `lessThanInclusive` `60`.\n"
        "Or `githubDaysSinceLastPush` `lessThan` `60`. Shall I?"
    )

    assert click_yes(step1)["action"] == {"name": "confirm_edit"}


@pytest.mark.parametrize(
    "message",
    [
        {"role": "user", "content": "test it on order-api"},
        # A card's suggestion sends words for the model.
        {"role": "user", "content": "test it on order-api", "action": {"name": "pick_chip"}},
    ],
)
def test_a_test_request_in_words_is_left_for_the_model(message):
    assert check_authoring._test_entity(message) is None


def test_save_it_in_words_is_left_for_the_model():
    assert not check_authoring.asks_to_save({"role": "user", "content": "save it"})


def test_the_examples_words_typed_are_left_for_the_model():
    words = check_authoring._EXAMPLE_CHOICE

    assert not check_authoring._picks_example({"role": "user", "content": words})


# ── the model never sees the action ──────────────────────────────────


def test_the_model_gets_only_role_and_content():
    assert for_model([_clicked("confirm_edit", "yes")]) == [{"role": "user", "content": "yes"}]


async def test_the_messages_sent_to_the_model_have_no_action(monkeypatch):
    seen = {}

    async def _fake_build_agent(*_args, **_kwargs):
        return object(), [], {}

    async def _fake_chunks(_agent, messages, parser, **_kwargs):
        seen["messages"] = messages
        parser.set_message("Sure.")
        return
        yield  # makes this an async generator

    monkeypatch.setattr(builder, "_build_agent", _fake_build_agent)
    monkeypatch.setattr(chat_stream, "yield_chunks", _fake_chunks)
    _ = [
        ev
        async for ev in orchestrator.stream_chat(
            messages=[_clicked("pick_chip", "Show me the facts")],
            token="t",
            user_sub="u",
            scope={"case_type": "check_authoring"},
        )
    ]

    assert all(set(m) == {"role", "content"} for m in seen["messages"])


# ── the request ──────────────────────────────────────────────────────


def test_a_message_takes_a_buttons_action():
    message = ChatMessage(
        role="user",
        content="Test it",
        action={"name": "test", "context": {"entityRef": "component:default/x"}},
    )

    assert message.model_dump(exclude_none=True)["action"]["context"] == {
        "entityRef": "component:default/x",
    }
    # A typed message carries none.
    assert "action" not in ChatMessage(role="user", content="hi").model_dump(exclude_none=True)


def test_button_actions_count_toward_the_request_limit():
    # 50 messages, each with 8 context values of the longest allowed size.
    big = {f"k{i}": "x" * CONTEXT_VALUE_MAX for i in range(8)}
    message = {"role": "user", "content": "x", "action": {"name": "pick_proposal", "context": big}}

    with pytest.raises(ValidationError, match="exceeds limit"):
        ChatRequest(messages=[message] * 50)
    # A real button's action is still well within it.
    ChatRequest(messages=[{**message, "action": {"name": "test", "context": {"entityRef": "x"}}}])


@pytest.mark.parametrize(
    "action",
    [
        {"name": "Not-A-Name"},
        {"name": "test", "extra": 1},
        {"name": "test", "context": {"entityRef": "x" * (CONTEXT_VALUE_MAX + 1)}},
        {"name": "test", "context": {f"k{i}": "v" for i in range(9)}},
    ],
)
def test_the_request_refuses_a_bad_action(action):
    with pytest.raises(ValidationError):
        ChatRequest(messages=[{"role": "user", "content": "x", "action": action}])


# ── the cards' buttons carry their action ────────────────────────────


def _events(surface):
    return {
        c["id"]: c["action"]["event"]
        for c in surface["createSurface"]["components"]
        if "action" in c
    }


def test_every_step1_card_carries_its_rule():
    rule = [("githubDaysSinceLastPush", "lessThan", 60)]

    plain = _events(a2ui.edit_question_surface(rule))["yes"]
    choices = _events(
        a2ui.choice_card_surface([(1, "a"), (2, "b")], None, {}, None, {2: rule}),
    )

    assert flat_conditions(plain["context"]["rule"]) == rule
    assert flat_conditions(choices["option_2"]["context"]["rule"]) == rule
    assert "rule" not in choices["option_1"]["context"]


def test_numbered_proposals_send_their_number_as_context():
    surface = a2ui.choice_card_surface([(1, "60 passes"), (2, "60 fails")], None, {}, None)

    events = _events(surface)

    assert events["option_2"] == {
        "name": "pick_proposal", "userMessage": "2", "context": {"choice": 2},
    }


def test_a_welcomes_fixed_choice_is_its_decision_button():
    card = {"title": "Edit this check", "summary": "What would you like to do?"}

    surface = a2ui.reply_card_surface(
        card, None, ["Explain this rule"], {"Explain this rule": "explain_rule"},
    )

    assert _events(surface)["choice_0"]["name"] == "explain_rule"


def test_a_models_choice_still_sends_its_words():
    card = {
        "title": "Ideas",
        "summary": "Which one?",
        "choices": [{"label": "Add a README check", "message": "Add a README check"}],
    }

    surface = a2ui.reply_card_surface(card, None)

    assert _events(surface)["choice_0"] == {
        "name": "pick_choice", "userMessage": "Add a README check",
    }


def test_a_pick_without_an_action_keeps_its_kind():
    assert a2ui._pick("PickChip", 0, Pick("a", "a"), "chip")["action"]["event"]["name"] == (
        "pick_chip"
    )
