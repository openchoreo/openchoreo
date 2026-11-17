# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""A2UI surfaces the drawer renders under a reply.

Built by code, not the model, in the A2UI v1.0 message format
(https://a2ui.org/concepts/messages/). A button's ``userMessage`` is sent
as the user's next chat message, so the usual approval check still
decides what happens next — the buttons add no new way to approve.
"""

from __future__ import annotations

import re
import uuid
from typing import Any

from pydantic import ValidationError

from src.agent.ask_view import COMPARISONS, KEEP_MESSAGE, AskOption, AskView, Editor
from src.agent.dry_run_view import (
    DryRun,
    actual_lines,
    entity_name,
    needed_lines,
    reason_words,
)
from src.agent.reply_view import NoticeView, Pick
from src.agent.rule_view import ChangeView, rule_lines, saved_change_view
from src.models import ReplyCard

A2UI_VERSION = "1.0"
# The drawer's own catalog: the basic Row / Text / Button APIs plus the
# ChangeCard / RuleLine / ChangeRow / OptionTile of an edit question, the
# AskCard / ValueEditor / AskOption / AskField of an edit reply that asks
# instead of proposing, the SaveCard of a check change, the NoticeCard /
# PickRow / PickChip of a reply that drafts no rule, the ReplyCard /
# ReplySection / ReplyLine the model fills for its other replies, the
# TestCard of a dry-run and the MessageCard
# when it doesn't, drawn with the portal's components.
# A2UI's processor needs a catalog on the surface even though the spec
# marks ``catalogId`` optional.
CATALOG_ID = "openchoreo.dev:portal-assistant/v1"


def _button(
    button_id: str, label: str, action: str, user_message: str, *, variant: str | None = None,
) -> list[dict[str, Any]]:
    """A Button and its Text label, as two components."""
    button: dict[str, Any] = {
        "id": button_id,
        "component": "Button",
        "child": f"{button_id}_label",
        "action": {"event": {"name": action, "userMessage": user_message}},
    }
    if variant:
        button["variant"] = variant
    return [button, {"id": f"{button_id}_label", "component": "Text", "text": label}]


def edit_question_surface(choices: list[int]) -> dict[str, Any]:
    """The answer buttons for an edit's confirmation question.

    One proposal (``choices`` empty or a single number) gets Yes / No;
    numbered choices get one button per choice, sending its number, plus
    No — "yes" alone doesn't say which choice.
    """
    if len(choices) > 1:
        buttons = [
            component
            for i, n in enumerate(choices)
            for component in _button(
                f"choice_{n}", f"Use choice {n}", "pick_choice", str(n),
                variant="primary" if i == 0 else None,
            )
        ]
    else:
        buttons = _button("yes", "Yes, change it", "confirm_edit", "yes", variant="primary")
    buttons += _button("no", "No", "reject_edit", "no")
    button_ids = [c["id"] for c in buttons if c["component"] == "Button"]
    return _surface([{"id": "root", "component": "Row", "children": button_ids}, *buttons])


def _surface(components: list[dict[str, Any]], kind: str = "edit-question") -> dict[str, Any]:
    return {
        "version": A2UI_VERSION,
        "createSurface": {
            "surfaceId": f"{kind}-{uuid.uuid4().hex[:12]}",
            "catalogId": CATALOG_ID,
            "components": components,
        },
    }


def _first_upper(text: str) -> str:
    return text[:1].upper() + text[1:]


def change_card_surface(view: ChangeView, check_name: str | None) -> dict[str, Any]:
    """The edit question as a card: the reply's sentence, the rule as it is
    now, and only the conditions that change, in plain words.

    One proposal gets Yes / No. Numbered choices get a small OptionTile
    each, sending its number, next to "Keep the current rule" (sends "no")
    — the same answers the approval check reads when the user types them.
    Only clear choices come here (``ChangeView.clear``).
    """
    lines = [_rule_line(i, label, value) for i, (label, value) in enumerate(view.current)]
    changes = [_change_row(i, row) for i, row in enumerate(view.changes)]

    tiles = [
        {
            "id": f"option_{option.number}",
            "component": "OptionTile",
            "badge": str(option.number),
            "value": _first_upper(option.value),
            "action": {
                "event": {"name": "pick_choice", "userMessage": str(option.number)},
            },
        }
        for option in view.options
    ]
    if tiles:
        buttons = _button(
            "no", "Keep the current rule", "reject_edit", "no", variant="borderless",
        )
    else:
        buttons = _button("yes", "Yes, change it", "confirm_edit", "yes", variant="primary")
        buttons += _button("no", "No", "reject_edit", "no")

    card: dict[str, Any] = {
        "id": "root",
        "component": "ChangeCard",
        "title": "Proposed change",
        "current": [line["id"] for line in lines],
        "changes": [change["id"] for change in changes],
        "footer": [t["id"] for t in tiles] + [c["id"] for c in buttons if c["component"] == "Button"],
    }
    if check_name:
        card["subtitle"] = check_name
    if view.summary:
        card["summary"] = view.summary
    return _surface([card, *lines, *changes, *tiles, *buttons])


def _rule_line(i: int, label: str, value: str) -> dict[str, Any]:
    return {"id": f"line_{i}", "component": "RuleLine", "label": label, "value": value}


def _change_row(i: int, row: Any) -> dict[str, Any]:
    change: dict[str, Any] = {
        "id": f"change_{i}", "component": "ChangeRow", "label": row.label, "state": row.state,
    }
    if row.before is not None:
        change["before"] = row.before
    if row.after is not None:
        change["after"] = row.after
    return change


def save_card_surface(
    confirmation: dict[str, Any], scope: dict[str, Any], note: str | None = None,
) -> dict[str, Any]:
    """The confirm card as a SaveCard: the same signed change, in the change card's style.

    ``card`` is every field of the ``confirmation_required`` event, unchanged
    — the drawer's card saves with its token through /chat/confirm exactly as
    before. Code adds the rule in plain words when it can be shown exactly:
    what changes for an edit, the conditions for a new check. ``note`` is
    the reply's own words (Markdown), shown at the top of the card, since the
    drawer shows the card instead of the reply's text.
    """
    rows: list[dict[str, Any]] = []
    if confirmation.get("kind") == "update":
        view = saved_change_view(
            confirmation.get("current_rule"), confirmation["new_rule"], scope,
        )
        rows = [_change_row(i, row) for i, row in enumerate(view.changes if view else [])]
    else:
        lines = rule_lines(confirmation["new_rule"], scope) or []
        rows = [_rule_line(i, label, value) for i, (label, value) in enumerate(lines)]
    root = {
        "id": "root",
        "component": "SaveCard",
        "card": {k: v for k, v in confirmation.items() if k != "type"},
        "plain": [row["id"] for row in rows],
    }
    if note:
        root["note"] = note
    return _surface([root, *rows], kind="save-card")


def _pick(component: str, i: int, pick: Pick, kind: str) -> dict[str, Any]:
    return {
        "id": f"{kind}_{i}",
        "component": component,
        "label": pick.label,
        "action": {"event": {"name": f"pick_{kind}", "userMessage": pick.message}},
    }


def notice_card_surface(view: NoticeView) -> dict[str, Any]:
    """A reply that drafts no rule, as a card: what's wrong in one sentence
    and clear answers to click. A click sends the answer as the next message.
    """
    picks = [_pick("PickRow", i, p, "pick") for i, p in enumerate(view.picks)]
    chips = [_pick("PickChip", i, p, "chip") for i, p in enumerate(view.chips)]
    buttons: list[dict[str, Any]] = []
    for i, pick in enumerate(view.buttons):
        buttons += _button(
            f"button_{i}", pick.label, "pick_button", pick.message,
            variant="primary" if i == 0 else "borderless",
        )
    card: dict[str, Any] = {
        "id": "root",
        "component": "NoticeCard",
        "tone": view.tone,
        "title": view.title,
        "summary": view.summary,
        "picks": [p["id"] for p in picks],
        "chips": [c["id"] for c in chips],
        "footer": [b["id"] for b in buttons if b["component"] == "Button"],
    }
    for key, value in (
        ("subtitle", view.subtitle),
        ("picksLabel", view.picks_label),
        ("chipsLabel", view.chips_label),
        ("note", view.note),
    ):
        if value:
            card[key] = value
    return _surface([card, *picks, *chips, *buttons], kind="notice")


def _sends(name: str, user_message: str | dict[str, str]) -> dict[str, Any]:
    return {"event": {"name": name, "userMessage": user_message}}


def _editor(i: int, editor: Editor) -> dict[str, Any]:
    # The editor writes its sentence to ``message`` as the user changes the
    # value; the button sends what is there.
    path = {"@path": f"/reply/edit_{i}"}
    component: dict[str, Any] = {
        "id": f"edit_{i}",
        "component": "ValueEditor",
        "label": editor.label,
        "kind": editor.kind,
        "value": editor.value,
        "template": editor.template,
        "message": path,
        "action": _sends("change_value", path),
    }
    if editor.kind == "number":
        component["comparison"] = editor.comparison
        component["comparisons"] = list(COMPARISONS.values())
    else:
        component["choices"] = ["Yes", "No"]
    if editor.remove:
        component["remove"] = _sends("remove_condition", editor.remove)
    return component


def _ask_option(option: AskOption) -> dict[str, Any]:
    component: dict[str, Any] = {
        "id": f"option_{option.number}",
        "component": "AskOption",
        "badge": str(option.number),
        "label": option.label,
    }
    if option.value is None:
        component["action"] = _sends("pick_option", option.message)
    else:
        path = {"@path": f"/reply/option_{option.number}"}
        component |= {
            "value": option.value,
            "template": option.message,
            "message": path,
            "action": _sends("pick_option", path),
        }
    return component


def ask_card_surface(view: AskView, check_name: str | None) -> dict[str, Any]:
    """An edit reply that asks instead of proposing, as a card: the rule in
    plain words with an editor per number or yes/no condition, or the
    reply's options, plus a text box and a button that keeps the rule.

    Every answer is sent as the next message, so _edit_phase still decides.
    A typed or edited answer goes through the surface's data model (A2UI
    two-way binding): the field writes the sentence to its path and its
    button's ``userMessage`` reads that path.
    """
    lines = [_rule_line(i, label, value) for i, (label, value) in enumerate(view.current)]
    editors = [_editor(i, editor) for i, editor in enumerate(view.editors)]
    options = [_ask_option(option) for option in view.options]
    text = {"@path": "/reply/text"}
    answer = {
        "id": "answer",
        "component": "AskField",
        "placeholder": view.placeholder,
        "value": text,
        "action": _sends("type_answer", text),
    }
    keep = _button("keep", view.keep, "keep_rule", KEEP_MESSAGE, variant="borderless")
    card: dict[str, Any] = {
        "id": "root",
        "component": "AskCard",
        "title": view.title,
        "current": [line["id"] for line in lines],
        "editors": [editor["id"] for editor in editors],
        "options": [option["id"] for option in options],
        "answer": [answer["id"]],
        "footer": [keep[0]["id"]],
    }
    if check_name:
        card["subtitle"] = check_name
    if view.summary:
        card["summary"] = view.summary
    return _surface([card, *lines, *editors, *options, answer, *keep], kind="ask")


def message_card_surface(text: str) -> dict[str, Any]:
    """A check authoring reply that no other card shows, as a card with its
    text (Markdown), so every reply in the chat reads the same way."""
    return _surface([{"id": "root", "component": "MessageCard", "text": text}], kind="message")


# How much of the model's card is shown: enough for a reply, never a wall.
_MAX_SECTIONS, _MAX_LINES, _MAX_CHOICES = 3, 8, 4


def _words(text: str | None, limit: int) -> str:
    """Plain text for the card: no Markdown marks, one line, at most ``limit``."""
    text = " ".join(re.sub(r"`|\*\*", "", text or "").split())
    return text if len(text) <= limit else text[: limit - 1].rstrip() + "…"


def reply_card_surface(raw: dict[str, Any] | None, check_name: str | None) -> dict[str, Any] | None:
    """The card the model filled for a check authoring reply, or None when
    it has no title or summary (the reply then gets the message card).

    The model never writes A2UI: it fills ``ReplyCard`` and code builds the
    components, in plain text and within limits. A choice only sends its
    sentence as the next message, so _edit_phase still decides what it does.
    """
    try:
        card = ReplyCard.model_validate(raw or {})
    except ValidationError:
        return None
    title, summary = _words(card.title, 80), _words(card.summary, 600)
    if not title or not summary:
        return None

    sections: list[dict[str, Any]] = []
    lines: list[dict[str, Any]] = []
    for i, section in enumerate(card.sections[:_MAX_SECTIONS]):
        label = _words(section.label, 60)
        # ReplyLine, not the change card's RuleLine: a value here can be a
        # few words longer, and it wraps instead of squeezing its label.
        rows = [
            {
                "id": f"line_{i}_{j}", "component": "ReplyLine",
                "label": _words(line.label, 80), "value": _words(line.value, 120),
            }
            for j, line in enumerate(section.lines[:_MAX_LINES])
            if line.label.strip() and line.value.strip()
        ]
        if label and rows:
            sections.append({
                "id": f"section_{i}", "component": "ReplySection", "label": label,
                "lines": [row["id"] for row in rows],
            })
            lines += rows
    choices = [
        _pick("PickRow", i, Pick(_words(c.label, 60), _words(c.message, 300)), "choice")
        for i, c in enumerate(
            [c for c in card.choices if c.label.strip() and c.message.strip()][:_MAX_CHOICES],
        )
    ]
    answer: list[dict[str, Any]] = []
    if card.ask and card.ask.strip():
        text = {"@path": "/reply/text"}
        answer = [{
            "id": "answer", "component": "AskField", "placeholder": _words(card.ask, 80),
            "value": text, "action": _sends("type_answer", text),
        }]

    root: dict[str, Any] = {
        "id": "root",
        "component": "ReplyCard",
        "title": title,
        "summary": summary,
        "sections": [section["id"] for section in sections],
        "choices": [choice["id"] for choice in choices],
        "answer": [field["id"] for field in answer],
    }
    if check_name:
        root["subtitle"] = check_name
    return _surface([root, *sections, *lines, *choices, *answer], kind="reply")


_TEST_SUMMARY = {
    "passed": "{name} meets this rule.",
    "failed": "{name} doesn't meet this rule.",
    "not-applicable": "This check doesn't apply to {name}.",
}


def _test_words(
    run: DryRun, scope: dict[str, Any],
) -> tuple[str, str | None, str, list[tuple[str, list[tuple[str, str]]]]]:
    """What a dry-run's result says, in plain words: the component's name and
    kind, the summary, and each section's label and lines (empty when it has
    none). Shared by the test card and the live result, so they match."""
    name, kind = entity_name(run.entity_ref)
    summary = _TEST_SUMMARY[run.status].format(name=name)
    if run.status == "not-applicable" and run.reasons:
        summary = f"{summary} {_words(' '.join(reason_words(run, scope)), 400)}"
    sections = [
        ("What the rule needs", needed_lines(run, scope)[:_MAX_LINES]),
        (f"What {name} has", actual_lines(run, scope)[:_MAX_LINES]),
    ]
    return name, kind, summary, sections


def dry_run_result_event(run: DryRun, scope: dict[str, Any]) -> dict[str, Any]:
    """A dry-run's result as soon as it comes back, for the drawer to show
    while the reply is being written: the words its test card shows later."""
    name, kind, summary, sections = _test_words(run, scope)
    event: dict[str, Any] = {
        "type": "dry_run_result",
        "status": run.status,
        "title": name,
        "summary": summary,
        "sections": [
            {"label": label, "lines": [{"label": row[0], "value": row[1]} for row in rows]}
            for label, rows in sections if rows
        ],
    }
    if kind:
        event["subtitle"] = kind
    return event


def dry_run_card_surface(run: DryRun, scope: dict[str, Any]) -> dict[str, Any]:
    """A dry-run's result as a card, built from dry_run_check's own call and
    result: the component, passed / failed / doesn't apply, what the rule
    needs and what the component has, in plain words."""
    name, kind, summary, parts = _test_words(run, scope)

    sections: list[dict[str, Any]] = []
    lines: list[dict[str, Any]] = []
    for i, (label, rows) in enumerate(parts):
        rows = [
            {"id": f"line_{i}_{j}", "component": "ReplyLine", "label": row[0], "value": row[1]}
            for j, row in enumerate(rows)
        ]
        if rows:
            sections.append({
                "id": f"section_{i}", "component": "ReplySection", "label": label,
                "lines": [row["id"] for row in rows],
            })
            lines += rows

    root: dict[str, Any] = {
        "id": "root",
        "component": "TestCard",
        "status": run.status,
        "title": name,
        "summary": summary,
        "sections": [section["id"] for section in sections],
    }
    if kind:
        root["subtitle"] = kind
    return _surface([root, *sections, *lines], kind="test")
