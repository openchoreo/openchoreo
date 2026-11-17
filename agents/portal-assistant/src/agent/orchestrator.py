# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Top-level streaming entry point.

Owns:
- ``stream_chat`` — runs one chat turn end-to-end and yields NDJSON
  StreamEvents.
- the streaming-loop helpers (``_yield_chunks``,
  ``_recover_from_structured_response``, ``_handle_stream_error``).
- the per-pod concurrency semaphore.

The agent build + middleware assembly live in ``builder.py``. The
agent is read-only: there is no action proposal / approval / execute
flow. ``WriteGuardMiddleware`` hard-refuses any mutating tool that
slips into the catalog so the agent cannot mutate state even if the
LLM tries.
"""

from __future__ import annotations

import asyncio
import logging
import re
import uuid
from collections.abc import AsyncIterator
from typing import Any

from langchain.agents.structured_output import StructuredOutputValidationError
from langchain_core.runnables import Runnable

from src.agent.a2ui import (
    ask_card_surface,
    change_card_surface,
    dry_run_card_surface,
    dry_run_result_event,
    edit_question_surface,
    message_card_surface,
    notice_card_surface,
    reply_card_surface,
    save_card_surface,
)
from src.agent.ask_view import ask_view, edit_view
from src.agent.builder import _build_agent
from src.agent.check_reply import RULE_FENCE_RE, reply_words, strip_step_labels
from src.agent.confirm_card import (
    SAVE_REQUEST_REPLY,
    build_confirmation,
    card_for_save_request,
    rule_fix_note,
)
from src.agent.dry_run_view import DryRun, read_dry_run
from src.agent.problem_view import ToolError, problem_view
from src.agent.recovery import recover_with_fallback
from src.agent.reply_view import notice_view
from src.agent.rule_view import change_view, understood
from src.agent.stream_events import ConfirmationRequiredEvent
from src.agent.stream_events import emit as _emit_event
from src.agent.stream_parser import ChatResponseParser
from src.config import settings
from src.logging_config import request_id_context
from src.models import RESPONSE_NAMES, get_current_utc

logger = logging.getLogger(__name__)


# Module-level semaphore caps concurrent chats per pod. Chat is much spikier
# than rca-agent's analysis (which caps at 5), so a higher default.
_semaphore: asyncio.Semaphore | None = None


def _get_semaphore() -> asyncio.Semaphore:
    global _semaphore
    if _semaphore is None:
        _semaphore = asyncio.Semaphore(settings.max_concurrent_chats)
    return _semaphore


def _stamp_current_time(messages: list[dict[str, str]]) -> list[dict[str, str]]:
    """Prefix the latest user turn with the current server time.

    Perch has no clock and must never synthesise timestamps (it hallucinates
    dates), so the frontend normally pre-computes the log window. But the
    observer's ``query_component_logs`` requires an explicit ``end_time``, and
    on an "is it fixed now?" follow-up the frontend window is stale — captured
    when the drawer opened, before the user's fix. We hand the model a
    trustworthy "now" here — per turn, from the server clock — so the prompt
    can anchor a fresh re-fetch on it. Injected into the message rather than the
    system prompt because the rendered system prompt is cached across turns
    (see builder._get_or_render_prompt) and would freeze the timestamp at first
    render.

    The latest user turn is normally the final message, but we scan backward
    for it so a trailing assistant (or other) turn can't silently suppress the
    stamp — the contract is "the latest user turn," wherever it sits.
    """
    idx = next(
        (i for i in reversed(range(len(messages))) if messages[i].get("role") == "user"),
        None,
    )
    if idx is None:
        return messages
    now = get_current_utc().isoformat()
    target = messages[idx]
    stamped = dict(target)
    stamped["content"] = f"[current server time: {now}]\n{target.get('content', '')}"
    return [*messages[:idx], stamped, *messages[idx + 1 :]]


# Words that approve an edit's Step 1 question, and the ways to pick one of
# its numbered choices. A reply approves only when it is made of these and
# nothing else: "yes change to 70" or "make it 90" is a new request.
_APPROVAL_WORDS = (
    r"(?:yes|yeah|yep|ok|okay|sure|please|confirm(?:ed)?|approved?|go ahead|do it"
    r"|please do|sounds good|looks good|correct|that'?s (?:right|correct|it))"
)
_SEP = r"[\s,.!;:]*"
_APPROVAL_ONLY_RE = re.compile(rf"(?:{_APPROVAL_WORDS}{_SEP})+", re.IGNORECASE)
_CHOICE_RE = re.compile(
    rf"(?:{_APPROVAL_WORDS}{_SEP})*"
    r"(?:(?:option|choice|number)\s*)?#?\(?(?:([1-9])|(?:the\s+)?(first|second|third|1st|2nd|3rd)"
    r"(?:\s+(?:one|option))?)\)?"
    rf"{_SEP}(?:{_APPROVAL_WORDS}{_SEP})*",
    re.IGNORECASE,
)
_ORDINALS = {"first": 1, "1st": 1, "second": 2, "2nd": 2, "third": 3, "3rd": 3}
# A numbered choice line in a Step 1 reply: "1. **Proposed rule:** …".
_CHOICE_LINE_RE = re.compile(r"^[ \t]*([1-9])[.)][ \t]", re.MULTILINE)
# What a Step 1 reply that proposes a change has: a "Proposed rule:" line,
# or a condition in backticks (`fact` `operator` `value`, or one span like
# `fact in [...]`) outside its "Current rule:" line. An open question
# ("what should change instead?") has neither.
_PROPOSED_RULE_RE = re.compile(r"Proposed rule\**[ \t]*:", re.IGNORECASE)
_CONDITION_RE = re.compile(
    r"`[^`\n]+`[ \t]+`[^`\n]+`[ \t]+`[^`\n]+`|`[A-Za-z][\w.]*[ \t]+[^`\n]+`",
)
_CURRENT_RULE_LINE_RE = re.compile(r"^.*Current rule\**[ \t]*:.*$", re.IGNORECASE | re.MULTILINE)

_STEP1_NOTE = (
    "[Automatic check — not written by the user] The user hasn't confirmed this change "
    "yet, so don't write the edited rule. Write your reply again as a confirmation: what "
    "the current rule checks, what you understood, the proposed rule (or numbered "
    "choices) with operators and values in backticks, and a question asking the user to "
    "confirm. No code block, no headings, and don't say the rule was validated or tested."
)
# A message that only asks to test the check on a component: "test it on
# order-api", "dry run on component:default/x", "try it on x". Anything more
# ("test it with 70 instead") is a change and is confirmed first.
_TEST_REQUEST_RE = re.compile(
    r"(?:(?:please|can you|could you)\s+)?(?:test|dry[- ]?run|try|run)"
    r"(?:\s+(?:it|this|that|the (?:check|rule|edit|change)))?"
    r"\s+(?:on|against|for)\s+(?:the\s+)?(?:component\s+)?"
    r"[`'\"]?[\w.:/-]+[`'\"]?(?:\s+component)?(?:\s+please)?[\s.!?]*",
    re.IGNORECASE,
)
_TEST_NOTE = (
    "[Automatic note — not written by the user] This message only asks for a test. Run "
    "dry_run_check on that component with the edited rule from your last reply that has one, "
    "or else the current rule, and report the result in plain words. Don't change the rule "
    "and don't write it in a code block."
)
# Added to a later edit message that doesn't approve the last proposal.
_NOT_APPROVED_NOTE = (
    "[Automatic note — not written by the user] This message doesn't confirm your last "
    "proposal. If it asks for a change, reply with a confirmation question for that "
    "change. Don't write the edited rule."
)


def _edits_saved_rule(scope: dict[str, Any] | None) -> bool:
    """An edit chat that has the saved rule (the chats the Step 1 guards apply to)."""
    scope = scope or {}
    return bool(
        scope.get("case_type") == "check_authoring"
        and scope.get("check_id")
        and scope.get("current_rule")
    )


def _proposes_rule(reply: str) -> bool:
    """Whether a Step 1 reply proposes a rule the user can say yes to."""
    return bool(
        _PROPOSED_RULE_RE.search(reply)
        or _CONDITION_RE.search(_CURRENT_RULE_LINE_RE.sub("", reply))
    )


def _shown_as_input_card(reply: str, scope: dict[str, Any] | None) -> bool:
    """Whether a Step 1 reply's choices are unclear (they differ in more than
    one condition), so the drawer shows the input card instead of them."""
    view = change_view(reply, scope or {})
    return bool(view and not view.clear)


def _approves(answer: str, step1: str) -> bool:
    """Whether ``answer``, and nothing else in it, approves the ``step1`` reply."""
    answer = answer.strip()
    choices = {int(n) for n in _CHOICE_LINE_RE.findall(step1)}
    if _APPROVAL_ONLY_RE.fullmatch(answer):
        # "yes" to two choices doesn't say which one.
        return len(choices) <= 1
    match = _CHOICE_RE.fullmatch(answer)
    if not match:
        return False
    picked = int(match.group(1)) if match.group(1) else _ORDINALS[match.group(2).lower()]
    # "1" to a single proposal means yes; otherwise it must be a listed choice.
    return picked in choices if len(choices) > 1 else picked == 1


def _edit_phase(messages: list[dict[str, str]], scope: dict[str, Any] | None) -> str | None:
    """``"apply"`` (Step 2), ``"propose"`` (Step 1), ``"test"`` or None (not an edit).

    A message that only asks to test on a component is ``"test"``: the model
    gets dry_run_check alone and the reply gets no save card.

    In an edit chat that has the saved rule, a message is Step 2 only when
    the previous assistant reply was a Step 1 question (no rule block) that
    proposed a rule and the user's whole reply approves it. Everything else
    — the first message, a changed request, a question, a "yes" to an open
    question, anything after a card — is Step 1: no tools, no card. Every
    other chat (a new check) is unchanged.
    """
    if not _edits_saved_rule(scope):
        return None
    previous = next((m for m in reversed(messages) if m.get("role") == "assistant"), None)
    latest = messages[-1] if messages and messages[-1].get("role") == "user" else {}
    if _TEST_REQUEST_RE.fullmatch((latest.get("content") or "").strip()):
        logger.info("Edit phase: test")
        return "test"
    if previous is None:
        reason = "first message"
    elif RULE_FENCE_RE.search(previous.get("content") or ""):
        reason = "the last reply wasn't a question"
    elif not _proposes_rule(previous.get("content") or ""):
        reason = "the last reply proposed no rule"
    elif _shown_as_input_card(previous.get("content") or "", scope):
        # Its choices weren't shown, so a number can't pick one.
        reason = "the last reply's choices were shown as the input card"
    elif _approves(latest.get("content") or "", previous.get("content") or ""):
        logger.info("Edit phase: apply")
        return "apply"
    else:
        reason = "not an approval"
    logger.info("Edit phase: propose (%s)", reason)
    return "propose"


def _save_card_ui(
    confirmation: dict[str, Any], scope: dict[str, Any] | None, note: str | None = None,
) -> dict[str, Any]:
    """The confirm card again as an A2UI SaveCard, sent right after it.

    Same data and token — read from the event as it goes on the wire, with
    its defaults — so the drawer draws this one and keeps using the
    ``confirmation_required`` event for everything else. ``note``: the
    reply's own words, shown in the card instead of above it.
    """
    wire = ConfirmationRequiredEvent.model_validate(confirmation).model_dump(
        mode="json", exclude_none=True,
    )
    return {"type": "a2ui", "messages": [save_card_surface(wire, scope or {}, note)]}


def _add_note(messages: list[dict[str, str]], note: str) -> list[dict[str, str]]:
    """``messages`` with ``note`` appended to the latest user turn."""
    *head, last = messages
    return [*head, {**last, "content": f"{last.get('content', '')}\n\n{note}"}]


async def stream_chat(
    *,
    messages: list[dict[str, str]],
    token: str,
    user_sub: str,
    scope: dict[str, Any] | None = None,
    backstage_token: str | None = None,
) -> AsyncIterator[str]:
    """Run one chat turn and yield NDJSON StreamEvents.

    Event types: tool_call, message_chunk, done, error.

    The agent is read-only — mutating tools are filtered out of the
    catalog and any that slip through are hard-refused by
    ``WriteGuardMiddleware``.

    ``backstage_token`` is the token Backstage issued on the signed-in
    user's behalf for this request (see ``_build_agent``).
    """
    request_id_context.set(f"msg_{uuid.uuid4().hex[:12]}")

    # "save this" right after a drafted check or edited rule: the confirm
    # card again, built by code from that reply — no model call needed.
    save_card = await card_for_save_request(
        messages, scope, user_sub=user_sub, backstage_token=backstage_token,
    )
    if save_card:
        yield _emit_event(save_card)
        yield _emit_event(_save_card_ui(save_card, scope))
        yield _emit_event({"type": "done", "message": SAVE_REQUEST_REPLY})
        return

    # Stamp the server clock onto the latest user turn ONCE and share it with
    # both the normal streaming path and the recovery fallback, so they anchor
    # on the same "now" (see _stamp_current_time).
    stamped_messages = _stamp_current_time(messages)
    edit_phase = _edit_phase(messages, scope)
    # A later edit message that doesn't approve the last proposal: tell the
    # model so, instead of leaving it to read the reply as a confirmation.
    if edit_phase == "propose" and any(m.get("role") == "assistant" for m in messages):
        stamped_messages = _add_note(stamped_messages, _NOT_APPROVED_NOTE)
    elif edit_phase == "test":
        stamped_messages = _add_note(stamped_messages, _TEST_NOTE)

    async with _get_semaphore():
        try:
            agent, _tools, _tools_by_name = await _build_agent(
                token,
                scope,
                user_sub=user_sub,
                backstage_token=backstage_token,
                edit_phase=edit_phase,
            )
            parser = ChatResponseParser()
            # A check authoring reply is shown as a card once it is complete,
            # and an edit reply waiting for the user's "yes" may be rewritten
            # below, so its text is sent only once checked, in ``done`` —
            # the user never sees text that gets replaced. Other chats
            # stream as before.
            stream_text = (scope or {}).get("case_type") != "check_authoring"

            # dry_run_check results this turn, for the test card, and tool
            # errors since the last tool that worked, for the problem card.
            dry_runs: list[DryRun] = []
            tool_errors: list[ToolError] = []
            async for ev in _yield_chunks(
                agent, stamped_messages, parser, stream_text=stream_text, dry_runs=dry_runs,
                scope=scope,
                tool_errors=tool_errors,
            ):
                yield ev

            # Final delta flush — when the model emits the structured
            # response as a single text block (some tool-using turns), the
            # parser's ``pop_delta`` inside ``_yield_chunks`` already
            # fired; this trailing call is idempotent and returns ""
            # in that case. Kept as a safety net so a never-fired-mid-
            # stream model still gets one ``message_chunk`` before
            # ``done`` lands.
            trailing = parser.pop_delta()
            if trailing and stream_text:
                yield _emit_event(
                    {"type": "message_chunk", "content": trailing},
                )

            # Check authoring: the card the model filled for this reply.
            card = parser.card

            # fix_prompt is a sibling field on the same ChatResponse JSON
            # the parser was reading; no second source of truth needed.
            # Cap at the wire-side backstop so a misbehaving model can't
            # ship an N-megabyte payload to the frontend.
            fix_prompt = (parser.fix_prompt or "").strip()
            if len(fix_prompt) > _FIX_PROMPT_MAX_CHARS:
                logger.warning(
                    "fix_prompt exceeded %d chars (got %d); truncating",
                    _FIX_PROMPT_MAX_CHARS, len(fix_prompt),
                )
                fix_prompt = fix_prompt[:_FIX_PROMPT_MAX_CHARS]

            # Post-stream recovery: ProviderStrategy is expected to fill
            # ``parser.message`` from streamed text (or, on rare fallback,
            # from ChatResponse tool-call args we also fed in above). If
            # both paths produced nothing, the model finished without an
            # answer — emit an explicit ``error`` event rather than a
            # ``done`` with empty ``message``. The drawer drops empty
            # done.message silently, which would leave the user staring
            # at a cleared streaming buffer with no signal at all.
            if not parser.message:
                logger.warning(
                    "[%s] parser.message empty after stream — likely the model "
                    "produced no ChatResponse via either text or tool-call args; "
                    "emitting error so the drawer surfaces a failure",
                    request_id_context.get(),
                )
                yield _emit_event(
                    {
                        "type": "error",
                        "message": (
                            "The assistant didn't produce a response "
                            f"(request_id: {request_id_context.get()}). "
                            "Please try again."
                        ),
                    },
                )
                return

            message = parser.message

            # An unapproved edit message must get the Step 1 question. When
            # the model wrote the edited rule instead, it gets one round to
            # write the question; DryRunStop keeps the tools off for it. The
            # first reply is kept if the rewrite fails or still has a rule.
            if edit_phase == "propose" and RULE_FENCE_RE.search(message):
                yield _emit_event({
                    "type": "tool_call",
                    "tool": "ask_first",
                    "activeForm": _WRITING_LABEL,
                })
                rewritten = await _rewrite_reply(
                    agent, stamped_messages, message, _STEP1_NOTE, must_contain="?",
                )
                if rewritten and not RULE_FENCE_RE.search(rewritten):
                    logger.info("Edit reply rewritten as the Step 1 question")
                    message, card = rewritten, None
                else:
                    logger.info("Edit reply kept: the rewrite failed or still has a rule")

            # The prompt's "Step 1 — confirm the change" style headings mean
            # nothing to the user; the model sometimes copies them anyway.
            if edit_phase:
                message = strip_step_labels(message)

            # Step 2 of an edit: the change as a confirm card, built by code
            # from the final message and saved only on the user's click.
            # Sent before ``done``; None for every other reply, and for an
            # edit the user hasn't approved yet (see _edit_phase).
            if edit_phase not in ("propose", "test"):
                confirmation = await build_confirmation(
                    message, scope, user_sub=user_sub, backstage_token=backstage_token,
                )
            else:
                confirmation = None
                if RULE_FENCE_RE.search(message):
                    logger.info(
                        "No confirm card: %s",
                        "the message only asks for a test" if edit_phase == "test"
                        else "the edit isn't approved yet (Step 1)",
                    )
            # The card's own validation found problems (e.g. the model
            # skipped validate_check): one round for the model to fix them.
            if confirmation and not confirmation["valid"]:
                yield _emit_event({
                    "type": "tool_call",
                    "tool": "fix_rule",
                    "activeForm": "Checking the rule again",
                })
                rewritten = await _rewrite_reply(
                    agent, stamped_messages, message,
                    rule_fix_note(confirmation["problems"]), must_contain="```",
                )
                if rewritten:
                    fixed = await build_confirmation(
                        rewritten, scope, user_sub=user_sub, backstage_token=backstage_token,
                    )
                    if fixed:
                        message, confirmation, card = rewritten, fixed, None
            if confirmation:
                yield _emit_event(confirmation)
                yield _emit_event(_save_card_ui(confirmation, scope, reply_words(message)))

            # An edit question waiting for the user's answer: a card that
            # shows the change in plain words, with answer buttons, built by
            # code (plain buttons when the rule can't be shown exactly). A
            # click sends the button's text as the next message, so
            # _edit_phase still decides. An edit reply that proposes no rule
            # (an open question, options in words) gets no Yes / No — there
            # is nothing to say yes to — but an ask card: the rule with an
            # editor per value, or the options, and a text box.
            # A check authoring reply that drafts no rule ("no fact
            # measures …", "which value?") gets a notice card the same way.
            # A dry-run's result gets the test card, built from the tool's own
            # result — unless a save card was sent: a second card would
            # replace it in the drawer.
            surface = None
            check_name = (scope or {}).get("check_name")
            # A turn whose last tool call failed gets the problem card, built
            # from the tool's own error.
            tested = dry_runs[-1] if dry_runs and not confirmation else None
            failed = tool_errors[-1] if tool_errors and not tested and not confirmation else None
            if (scope or {}).get("case_type") == "check_authoring" and (
                tested or failed or not RULE_FENCE_RE.search(message)
            ):
                notice = None if tested or failed else notice_view(message, scope or {})
                if tested:
                    surface = dry_run_card_surface(tested, scope or {})
                elif failed:
                    surface = notice_card_surface(problem_view(failed))
                elif notice:
                    surface = notice_card_surface(notice)
                elif edit_phase == "propose" and _proposes_rule(message):
                    view = change_view(message, scope or {})
                    if view and view.clear:
                        surface = change_card_surface(view, check_name)
                    elif view and (ask := edit_view(scope or {}, understood(message))):
                        # Choices that differ in more than one condition
                        # read badly as buttons: ask for the value instead.
                        surface = ask_card_surface(ask, check_name)
                    elif view:
                        surface = change_card_surface(view, check_name)
                    else:
                        choices = sorted({int(n) for n in _CHOICE_LINE_RE.findall(message)})
                        surface = edit_question_surface(choices)
                elif edit_phase and not _proposes_rule(message):
                    ask = ask_view(message, scope or {})
                    if ask:
                        surface = ask_card_surface(ask, check_name)
                # Any other check authoring reply without a rule: the card
                # the model filled, or else its text in a card, so every
                # reply looks the same.
                if surface is None:
                    surface = reply_card_surface(card, check_name)
                if surface is None and message.strip():
                    surface = message_card_surface(message)
            if surface:
                shown = surface["createSurface"]["components"][0]["component"]
                logger.info(
                    "Reply shown as %s%s", shown,
                    {
                        "ReplyCard": " (the model's card: no code card read the reply)",
                        "MessageCard": " (no code card read the reply, the model's card unusable)",
                    }.get(shown, ""),
                )
                yield _emit_event({"type": "a2ui", "messages": [surface]})

            done_payload: dict[str, Any] = {
                "type": "done",
                "message": message,
            }
            if fix_prompt:
                done_payload["fix_prompt"] = fix_prompt
            yield _emit_event(done_payload)

        except Exception as e:
            async for err_event in _handle_stream_error(e, stamped_messages, scope):
                yield err_event


# ── Helpers used by stream_chat ────────────────────────────────────


_REWRITE_TIMEOUT_S = 30


async def _rewrite_reply(
    agent: Runnable,
    messages: list[dict[str, str]],
    draft: str,
    correction: str,
    *,
    must_contain: str,
) -> str | None:
    """The model's reply written again after a code check, or None.

    Runs the same agent once more, not streamed, with the first draft and
    the correction appended. On any failure, or a reply without
    ``must_contain`` (e.g. no proposal, no rule block), the first draft is
    kept.
    """
    history = [
        *messages,
        {"role": "assistant", "content": draft},
        {"role": "user", "content": correction},
    ]
    try:
        state = await asyncio.wait_for(
            agent.ainvoke({"messages": history}), _REWRITE_TIMEOUT_S,
        )
    except Exception as exc:  # noqa: BLE001 — keep the first draft
        logger.warning("Rewrite failed (%s); keeping the first reply", exc)
        return None
    response = state.get("structured_response") if isinstance(state, dict) else None
    text = getattr(response, "message", None)
    if not isinstance(text, str) or must_contain not in text:
        logger.warning("Rewrite didn't keep the expected shape; keeping the first reply")
        return None
    logger.info("Reply rewritten after a code check")
    return text


def _tool_text(message: Any) -> str:
    content = getattr(message, "content", "")
    if isinstance(content, list):
        return " ".join(b.get("text", "") if isinstance(b, dict) else str(b) for b in content)
    return str(content)


async def _yield_chunks(
    agent: Runnable,
    messages: list[dict[str, str]],
    parser: ChatResponseParser,
    *,
    stream_text: bool = True,
    dry_runs: list[DryRun] | None = None,
    tool_errors: list[ToolError] | None = None,
    scope: dict[str, Any] | None = None,
) -> AsyncIterator[str]:
    """Stream LangChain agent chunks and emit per-chunk NDJSON events.

    Uses ``stream_mode="messages"`` (single mode) — same as rca-agent.
    In single-mode, LangGraph routes the structured-output JSON through
    the messages channel as TEXT blocks that stream token-by-token. The
    dual ``["messages", "values"]`` form (previously used here) routes
    the structured response into the ``values`` channel as one final
    snapshot, which collapsed the final answer into a single dump on
    the wire. We pay for the simpler streaming by losing the agent's
    final ``structured_response`` snapshot — fine because the parser
    extracts both ``message`` and ``fix_prompt`` from the streamed
    JSON itself.

    Each text-block push is followed by a ``pop_delta`` call so the
    drawer paints text as it arrives. With ``stream_text=False`` the
    parser still reads every chunk but no ``message_chunk`` is sent;
    the text arrives only in ``done``, and a ``write_reply`` tool_call
    tells the drawer when the model starts writing it.

    Each dry_run_check result is added to ``dry_runs``, with the component
    and rule from its call, and sent at once as a ``dry_run_result`` event
    in its test card's words (fact labels from ``scope``). ``tool_errors``
    holds the tool errors since the last tool that worked: empty when the
    turn's last tool call succeeded.
    """

    def _flush_delta() -> str | None:
        delta = parser.pop_delta()
        if not delta or not stream_text:
            return None
        return _emit_event({"type": "message_chunk", "content": delta})

    # ChatResponse tool-call indices seen so far. The model emits the
    # ``name`` once at the start of a tool call; subsequent chunks for
    # the same index carry only ``args``. Persisting this set across
    # chunks lets the parser keep reassembling JSON after the first
    # chunk reveals the name.
    chat_response_indices: set[int] = set()
    # Tool call arguments by call id, streamed in pieces by index, so a
    # dry_run_check result can be read with the component and rule it ran.
    call_ids: dict[int, str] = {}
    call_args: dict[str, str] = {}
    # A held-back reply shows nothing while the model writes it, so the
    # drawer is told when that starts — again if a tool ran in between.
    writing = False

    try:
        async for chunk, _ in agent.astream(
            {"messages": list(messages)},
            stream_mode="messages",
        ):
            # Drop ToolMessage chunks. They also carry ``content_blocks``
            # with ``type: "text"`` blocks (the tool's result text), and
            # if we let those reach ``parser.push`` they pollute the JSON
            # buffer — partial-JSON parsing breaks for the rest of the
            # turn and the final message_chunk events never fire.
            # ``ToolMessage.type == "tool"``; AIMessageChunk's class
            # attribute is "AIMessageChunk", not "ai" (don't filter on
            # equality with "ai" — older RCA pattern relied on a
            # ``content: str`` check that no longer holds in current
            # langchain-core, where AI chunks also have list content).
            if getattr(chunk, "type", None) == "tool":
                if tool_errors is not None:
                    if getattr(chunk, "status", None) == "error":
                        tool_errors.append(ToolError(
                            getattr(chunk, "name", None) or "", _tool_text(chunk),
                        ))
                    else:
                        tool_errors.clear()
                if dry_runs is not None and getattr(chunk, "name", None) == "dry_run_check":
                    run = read_dry_run(
                        call_args.get(getattr(chunk, "tool_call_id", None) or ""),
                        getattr(chunk, "content", None),
                    )
                    if run:
                        dry_runs.append(run)
                        yield _emit_event(dry_run_result_event(run, scope or {}))
                continue

            # ChatResponse can land via either path depending on what
            # LangChain decides per turn — ProviderStrategy normally
            # streams the JSON as ``text`` blocks, but a model/runtime
            # quirk can still emit it as a final ``ChatResponse``
            # tool-call whose args carry the same JSON shape. We feed
            # both channels into the parser so the post-stream guard
            # below has something to read even on the rare fallback.
            for tc in getattr(chunk, "tool_call_chunks", None) or []:
                idx = tc.get("index")
                name = tc.get("name")
                if name in RESPONSE_NAMES and idx is not None:
                    chat_response_indices.add(idx)
                if tc.get("id") and idx is not None:
                    call_ids[idx] = tc["id"]
                    call_args[tc["id"]] = ""
                if idx in call_ids and tc.get("args"):
                    call_args[call_ids[idx]] += tc["args"]

            pushed = False
            for block in getattr(chunk, "content_blocks", None) or []:
                block_type = block.get("type")
                if block_type == "tool_call_chunk":
                    tool_name = block.get("name")
                    if tool_name and tool_name not in RESPONSE_NAMES:
                        # Don't surface the structured-output tool as a
                        # tool_call event — it isn't a real read tool the
                        # user should see in the working indicator.
                        writing = False
                        yield _emit_event(
                            {
                                "type": "tool_call",
                                "tool": tool_name,
                                "activeForm": _active_form(tool_name),
                                "args": block.get("args", ""),
                            }
                        )
                elif block_type == "text":
                    text = block.get("text", "")
                    if text:
                        parser.push(text)
                        pushed = True

            # If THIS chunk carries ChatResponse tool-call args, push
            # the partial JSON into the same parser so the message /
            # fix_prompt fields surface either way.
            for tc in getattr(chunk, "tool_call_chunks", None) or []:
                idx = tc.get("index")
                args_str = tc.get("args") or ""
                if idx in chat_response_indices and args_str:
                    parser.push(args_str)
                    pushed = True

            if pushed and not stream_text and not writing:
                writing = True
                yield _emit_event({
                    "type": "tool_call", "tool": "write_reply", "activeForm": _WRITING_LABEL,
                })

            # One flush per outer chunk — keeps the event rate proportional
            # to the model's token rate without firing on every micro-update.
            delta_event = _flush_delta()
            if delta_event is not None:
                yield delta_event
    except StructuredOutputValidationError as exc:
        # Log why parsing failed and a bounded head of what the model sent,
        # so an empty-message turn can be diagnosed from the logs alone.
        raw = getattr(exc.ai_message, "content", "")
        logger.warning(
            "Structured output validation failed; using streamed content "
            "(error: %s; raw output head: %r)",
            exc.source,
            str(raw)[:1000],
        )


# Hard cap on the fix_prompt payload. The system-prompt instruction asks
# the model to keep it ≤ 2000 chars (see perch_prompt.j2's BUILD-FAILURE
# block); this is the wire-side backstop that mirrors that contract in
# case the model overshoots. A pasted prompt at this size already
# stretches the CodeRabbit/Cursor input boxes — anything bigger is
# almost always log noise that dilutes the actionable excerpt.
_FIX_PROMPT_MAX_CHARS = 2_000


async def _handle_stream_error(
    err: Exception,
    messages: list[dict[str, str]],
    scope: dict[str, Any] | None,
) -> AsyncIterator[str]:
    """Translate a stream-loop exception into user-facing events."""
    logger.error("Chat stream error: %s", err, exc_info=True)
    err_str = str(err)
    is_recursion = (
        "Recursion limit" in err_str or "GRAPH_RECURSION_LIMIT" in err_str
    )
    if is_recursion:
        try:
            recovery = await recover_with_fallback(
                messages=list(messages), scope=scope,
            )
        except Exception as fallback_err:  # noqa: BLE001
            logger.error(
                "recover_with_fallback unexpectedly raised: %s",
                fallback_err,
                exc_info=True,
            )
            yield _emit_event(
                {
                    "type": "error",
                    "message": (
                        f"An internal error occurred (request_id: {request_id_context.get()})."
                    ),
                },
            )
            yield _emit_event({"type": "done", "message": ""})
        else:
            logger.warning(
                "Chat recovered via fallback path: source=%s request_id=%s",
                recovery.source,
                request_id_context.get(),
            )
            yield _emit_event({"type": "message_chunk", "content": recovery.text})
            yield _emit_event(
                {
                    "type": "done",
                    "message": recovery.text,
                    "recovery": recovery.source,
                },
            )
    else:
        yield _emit_event(
            {
                "type": "error",
                "message": (
                    f"An internal error occurred (request_id: {request_id_context.get()})."
                ),
            },
        )
        yield _emit_event({"type": "done", "message": ""})


# What the user is waiting for, by check authoring tool. No trailing "…":
# the drawer animates its own dots after the label.
_TOOL_LABELS = {
    "validate_check": "Checking the rule",
    "dry_run_check": "Testing the check",
    "get_entity_facts": "Reading the component's facts",
    "list_fact_schemas": "Reading the facts you can use",
    "list_checks": "Looking at existing checks",
    "get_check": "Looking at existing checks",
}
_WRITING_LABEL = "Writing the reply"


def _active_form(tool_name: str) -> str:
    """Best-effort human-readable progress label rendered while a tool runs."""
    if tool_name in _TOOL_LABELS:
        return _TOOL_LABELS[tool_name]
    name = tool_name.replace("_", " ")
    if tool_name.startswith("list_"):
        return f"Listing {name[5:]}"
    if tool_name.startswith("get_"):
        return f"Looking up {name[4:]}"
    return f"Running {name}"
