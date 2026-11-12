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

from src.agent.a2ui import edit_question_surface
from src.agent.builder import _build_agent
from src.agent.check_reply import RULE_FENCE_RE, strip_step_labels
from src.agent.confirm_card import (
    SAVE_REQUEST_REPLY,
    build_confirmation,
    card_for_save_request,
    rule_fix_note,
)
from src.agent.recovery import recover_with_fallback
from src.agent.stream_events import emit as _emit_event
from src.agent.stream_parser import ChatResponseParser
from src.config import settings
from src.logging_config import request_id_context
from src.models import get_current_utc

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

_STEP1_NOTE = (
    "[Automatic check — not written by the user] The user hasn't confirmed this change "
    "yet, so don't write the edited rule. Write your reply again as a confirmation: what "
    "the current rule checks, what you understood, the proposed rule (or numbered "
    "choices) with operators and values in backticks, and a question asking the user to "
    "confirm. No code block, no headings, and don't say the rule was validated or tested."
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
    """``"apply"`` (Step 2), ``"propose"`` (Step 1) or None (not an edit).

    In an edit chat that has the saved rule, a message is Step 2 only when
    the previous assistant reply was a Step 1 question (no rule block) and
    the user's whole reply approves it. Everything else — the first message,
    a changed request, a question, anything after a card — is Step 1: no
    tools, no card. Every other chat (a new check) is unchanged.
    """
    if not _edits_saved_rule(scope):
        return None
    previous = next((m for m in reversed(messages) if m.get("role") == "assistant"), None)
    latest = messages[-1] if messages and messages[-1].get("role") == "user" else {}
    if previous is None:
        reason = "first message"
    elif RULE_FENCE_RE.search(previous.get("content") or ""):
        reason = "the last reply wasn't a question"
    elif _approves(latest.get("content") or "", previous.get("content") or ""):
        logger.info("Edit phase: apply")
        return "apply"
    else:
        reason = "not an approval"
    logger.info("Edit phase: propose (%s)", reason)
    return "propose"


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
            # An edit reply waiting for the user's "yes" may be rewritten
            # below, so its text is sent only once checked, in ``done`` —
            # the user never sees a draft that gets replaced.
            stream_text = edit_phase != "propose"

            async for ev in _yield_chunks(
                agent, stamped_messages, parser, stream_text=stream_text,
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
                    "activeForm": "Turning the reply into a confirmation question…",
                })
                rewritten = await _rewrite_reply(
                    agent, stamped_messages, message, _STEP1_NOTE, must_contain="?",
                )
                if rewritten and not RULE_FENCE_RE.search(rewritten):
                    logger.info("Edit reply rewritten as the Step 1 question")
                    message = rewritten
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
            if edit_phase != "propose":
                confirmation = await build_confirmation(
                    message, scope, user_sub=user_sub, backstage_token=backstage_token,
                )
            else:
                confirmation = None
                if RULE_FENCE_RE.search(message):
                    logger.info("No confirm card: the edit isn't approved yet (Step 1)")
            # The card's own validation found problems (e.g. the model
            # skipped validate_check): one round for the model to fix them.
            if confirmation and not confirmation["valid"]:
                yield _emit_event({
                    "type": "tool_call",
                    "tool": "fix_rule",
                    "activeForm": "Fixing problems in the rule…",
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
                        message, confirmation = rewritten, fixed
            if confirmation:
                yield _emit_event(confirmation)

            # An edit question waiting for the user's answer: answer buttons
            # under it, built by code. A click sends the button's text as the
            # next message, so _edit_phase still decides.
            if edit_phase == "propose" and "?" in message and not RULE_FENCE_RE.search(message):
                choices = sorted({int(n) for n in _CHOICE_LINE_RE.findall(message)})
                yield _emit_event({"type": "a2ui", "messages": [edit_question_surface(choices)]})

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


async def _yield_chunks(
    agent: Runnable,
    messages: list[dict[str, str]],
    parser: ChatResponseParser,
    *,
    stream_text: bool = True,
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
    the text arrives only in ``done``.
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
                if name == "ChatResponse" and idx is not None:
                    chat_response_indices.add(idx)

            for block in getattr(chunk, "content_blocks", None) or []:
                block_type = block.get("type")
                if block_type == "tool_call_chunk":
                    tool_name = block.get("name")
                    if tool_name and tool_name != "ChatResponse":
                        # Don't surface the structured-output tool as a
                        # tool_call event — it isn't a real read tool the
                        # user should see in the working indicator.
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

            # If THIS chunk carries ChatResponse tool-call args, push
            # the partial JSON into the same parser so the message /
            # fix_prompt fields surface either way.
            for tc in getattr(chunk, "tool_call_chunks", None) or []:
                idx = tc.get("index")
                args_str = tc.get("args") or ""
                if idx in chat_response_indices and args_str:
                    parser.push(args_str)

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


def _active_form(tool_name: str) -> str:
    """Best-effort human-readable progress label rendered while a tool runs."""
    name = tool_name.replace("_", " ")
    if tool_name.startswith("list_"):
        return f"Listing {name[5:]}"
    if tool_name.startswith("get_"):
        return f"Looking up {name[4:]}"
    return f"Running {name}"
