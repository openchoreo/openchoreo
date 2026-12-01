# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Top-level streaming entry point.

Owns ``stream_chat``, which runs one chat turn end-to-end and yields NDJSON
StreamEvents. The streaming loop, its error reply and the per-pod
concurrency semaphore it runs on live in ``chat_stream.py``, shared with a
check authoring chat's turn, which lives in ``check_authoring.py``
(``stream_chat`` calls it once).

The agent build + middleware assembly live in ``builder.py``. The
agent is read-only: there is no action proposal / approval / execute
flow. ``WriteGuardMiddleware`` hard-refuses any mutating tool that
slips into the catalog so the agent cannot mutate state even if the
LLM tries.
"""

from __future__ import annotations

import logging
import uuid
from collections.abc import AsyncIterator
from typing import Any

from src.agent import builder, chat_stream, check_authoring
from src.agent.stream_events import emit as _emit_event
from src.agent.stream_parser import ChatResponseParser
from src.agent.user_action import (
    for_model,
)
from src.logging_config import request_id_context

logger = logging.getLogger(__name__)


async def stream_chat(
    *,
    messages: list[dict[str, Any]],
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
    user's behalf for this request (see ``_build_agent``). A check
    authoring chat's turn is check_authoring.stream_turn.
    """
    request_id_context.set(f"msg_{uuid.uuid4().hex[:12]}")
    if (scope or {}).get("case_type") == "check_authoring":
        async for event in check_authoring.stream_turn(
            messages=messages,
            token=token,
            user_sub=user_sub,
            scope=scope,
            backstage_token=backstage_token,
        ):
            yield event
        return

    # Stamp the server clock onto the latest user turn ONCE and share it with
    # both the normal streaming path and the recovery fallback, so they anchor
    # on the same "now" (see chat_stream.stamp_current_time).
    # The model gets each message's words only, not the button it came from.
    stamped_messages = chat_stream.stamp_current_time(for_model(messages))

    async with chat_stream.get_semaphore():
        try:
            agent, _tools, _tools_by_name = await builder._build_agent(
                token,
                scope,
                user_sub=user_sub,
                backstage_token=backstage_token,
            )
            parser = ChatResponseParser()

            async for ev in chat_stream.yield_chunks(agent, stamped_messages, parser, scope=scope):
                yield ev

            # Final delta flush — when the model emits the structured
            # response as a single text block (some tool-using turns), the
            # parser's ``pop_delta`` inside ``chat_stream.yield_chunks`` already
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
            if len(fix_prompt) > chat_stream.FIX_PROMPT_MAX_CHARS:
                logger.warning(
                    "fix_prompt exceeded %d chars (got %d); truncating",
                    chat_stream.FIX_PROMPT_MAX_CHARS, len(fix_prompt),
                )
                fix_prompt = fix_prompt[:chat_stream.FIX_PROMPT_MAX_CHARS]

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

            done_payload: dict[str, Any] = {
                "type": "done",
                "message": parser.message,
            }
            if fix_prompt:
                done_payload["fix_prompt"] = fix_prompt
            yield _emit_event(done_payload)

        except Exception as e:
            async for err_event in chat_stream.handle_stream_error(e, stamped_messages, scope):
                yield err_event
