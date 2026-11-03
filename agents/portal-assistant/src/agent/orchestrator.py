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
import json
import logging
import uuid
from collections.abc import AsyncIterator
from typing import Any

from langchain.agents.structured_output import StructuredOutputValidationError
from langchain_core.runnables import Runnable

from src.agent.builder import _build_agent, _current_rule_summary
from src.agent.confirm_card import (
    SAVE_REQUEST_REPLY,
    build_confirmation,
    card_for_save_request,
    rule_fix_note,
)
from src.agent.edit_suggestions import complete_suggestions
from src.agent.number_guard import annotate_step1_numbers, saved_mismatches, step1_correction
from src.agent.step1_outcomes import annotate_new_check, annotate_proposals
from src.agent.recovery import recover_with_fallback
from src.agent.requested_test import add_requested_test, requested_entity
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


_RULE_ROOT_KEYS = {"all", "any", "not", "condition"}


def _rule_json_as_message(raw: Any) -> str | None:
    """Recover a check_authoring turn where the model emitted the rule itself.

    In JSON-output mode a small model asked for "a message that is a json
    block" sometimes sends the rule (``{"conditions": ...}`` or a bare
    ``{"all": ...}``) as its whole output instead of ``{"message": ...}``.
    Wrap that rule in a fenced block so the user still gets it; anything
    else returns ``None`` and the normal empty-message error stands.
    """
    try:
        data = json.loads(str(raw))
    except (TypeError, ValueError):
        return None
    if not isinstance(data, dict) or "message" in data:
        return None
    if set(data) == {"conditions"}:
        rule = data
    elif len(data) == 1 and set(data) <= _RULE_ROOT_KEYS:
        rule = {"conditions": data}
    else:
        return None
    return f"```json\n{json.dumps(rule, indent=2)}\n```"


def _stamp_check_context(
    messages: list[dict[str, str]], scope: dict[str, Any] | None,
) -> list[dict[str, str]]:
    """Prefix the latest user turn with the check being edited.

    The check's rule, name and description are in the system prompt, but
    gpt-4o-mini copies the prompt's worked examples instead (e.g. answers
    "githubVisibility equal public" for a check that requires "private").
    Repeating them right next to the user's request, like the server-time
    stamp, keeps the model on the real check. Only for check_authoring
    edit chats; the drawer never shows this text.
    """
    if not scope or scope.get("case_type") != "check_authoring" or not scope.get("check_id"):
        return messages
    idx = next(
        (i for i in reversed(range(len(messages))) if messages[i].get("role") == "user"),
        None,
    )
    if idx is None:
        return messages
    rule = _current_rule_summary(scope) or "(not forwarded — load it with get_check)"
    # The saved text can disagree with the rule; the rule is what runs.
    mismatches = [
        f"Text vs rule: {mismatch} The rule is what is saved and evaluated — "
        "describe the current rule from the rule, not from the text."
        for mismatch in saved_mismatches(scope)
    ]
    context = "\n".join([
        "<check-context>",
        f'Editing check "{scope.get("check_name") or scope["check_id"]}"',
        f"Current rule (exact): {rule}",
        f"Description: {scope.get('check_description') or '(empty)'}",
        f"How to pass: {scope.get('check_solution') or '(empty)'}",
        *mismatches,
        "</check-context>",
    ])
    stamped = dict(messages[idx])
    stamped["content"] = f"{context}\n{stamped.get('content', '')}"
    return [*messages[:idx], stamped, *messages[idx + 1 :]]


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
    stamped_messages = _stamp_check_context(_stamp_current_time(messages), scope)

    async with _get_semaphore():
        try:
            agent, _tools, _tools_by_name = await _build_agent(
                token,
                scope,
                user_sub=user_sub,
                backstage_token=backstage_token,
            )
            parser = ChatResponseParser()

            async for ev in _yield_chunks(agent, stamped_messages, parser):
                yield ev

            # Final delta flush — when the model emits the structured
            # response as a single text block (some tool-using turns), the
            # parser's ``pop_delta`` inside ``_yield_chunks`` already
            # fired; this trailing call is idempotent and returns ""
            # in that case. Kept as a safety net so a never-fired-mid-
            # stream model still gets one ``message_chunk`` before
            # ``done`` lands.
            trailing = parser.pop_delta()
            if trailing:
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

            # check_authoring edits: make sure every Name / Description /
            # How to pass text the edit affects gets a copyable suggestion.
            # No-op for every other reply.
            message = await complete_suggestions(parser.message, scope)
            # Step 1 of an edit: exact pass/fail per proposal, and no
            # "keep the current rule" choice. No-op for every other reply.
            message = annotate_proposals(message, scope)
            # A new check: who passes its rule, so a rule that encodes the
            # failing state shows up next to the Description.
            message = annotate_new_check(message, scope)
            latest_user = next(
                (m.get("content", "") for m in reversed(messages) if m.get("role") == "user"), "",
            )
            # A proposal using a number the user didn't ask for ("require
            # two approvals" → ≥ 1): the model writes Step 1 once more,
            # told what's wrong, before the user sees it.
            correction = step1_correction(message, scope, latest_user)
            if correction:
                yield _emit_event({
                    "type": "tool_call",
                    "tool": "check_proposal",
                    "activeForm": "Double-checking the proposed rule…",
                })
                rewritten = await _rewrite_reply(
                    agent, stamped_messages, message, correction, must_contain="Proposed rule",
                )
                if rewritten:
                    message = annotate_proposals(rewritten, scope)
            # ...and a warning if its numbers still don't add up (the user
            # asked for 2 but it proposes 1; the saved text says 3, the rule 2).
            message = annotate_step1_numbers(message, scope, latest_user)

            # Step 2 of an edit: the change as a confirm card, built by code
            # from the final message and saved only on the user's click.
            # Sent before ``done``; None for every other reply.
            confirmation = await build_confirmation(
                message, scope, user_sub=user_sub, backstage_token=backstage_token,
            )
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
                    rewritten = annotate_new_check(await complete_suggestions(rewritten, scope), scope)
                    fixed = await build_confirmation(
                        rewritten, scope, user_sub=user_sub, backstage_token=backstage_token,
                    )
                    if fixed:
                        message, confirmation = rewritten, fixed
            # "…and test it on order-api": the dry-run the model skipped in
            # Step 2, run by code on the card's rule.
            entity_ref = requested_entity(message, messages, confirmation)
            if entity_ref and backstage_token:
                yield _emit_event({
                    "type": "tool_call",
                    "tool": "dry_run_check",
                    "activeForm": f"Testing on {entity_ref}…",
                })
                message = await add_requested_test(
                    message, entity_ref, confirmation, backstage_token=backstage_token,
                )
            if confirmation:
                yield _emit_event(confirmation)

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
    drawer paints text as it arrives.
    """

    def _flush_delta() -> str | None:
        delta = parser.pop_delta()
        if not delta:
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
        if not parser.message:
            recovered = _rule_json_as_message(raw)
            if recovered:
                logger.warning("Recovered a bare check rule as the message")
                parser.set_message(recovered)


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
