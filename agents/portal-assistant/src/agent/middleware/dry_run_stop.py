# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

import json
import logging
import re
from collections.abc import Awaitable, Callable

from langchain.agents.middleware import AgentMiddleware, ModelRequest, ModelResponse
from langchain.messages import ToolMessage
from langchain.tools.tool_node import ToolCallRequest
from langgraph.types import Command

logger = logging.getLogger(__name__)

# dry_run_check statuses that are a final answer. "invalid" is not here: the
# tool raises an error for it so the model can fix the rule and retry.
_RESULT_STATUSES = frozenset({"passed", "failed", "not-applicable"})

# Matches the prompt's "at most 3 dry_run_check calls"; 6 tool calls is
# more than a successful check_authoring turn needs.
_MAX_DRY_RUNS = 3
_MAX_TOOL_CALLS = 6

# The user asked to test the check on a component. Without this, the model
# gets no dry-run tools: gpt-4o-mini otherwise guesses component names and
# dry-runs them on turns where nobody asked for a test.
_TEST_INTENT_RE = re.compile(
    r"\b(?:test(?:s|ed|ing)?|dry[\s-]?run|try it on|run it on)\b|component:",
    re.IGNORECASE,
)


# The orchestrator's stamp of the edited check (see _stamp_check_context).
_CHECK_CONTEXT_RE = re.compile(r"<check-context>[\s\S]*?</check-context>")


def _text(message: object) -> str:
    content = getattr(message, "content", "")
    if isinstance(content, list):
        return " ".join(b.get("text", "") if isinstance(b, dict) else str(b) for b in content)
    return str(content)


def _asked_to_test(messages: list) -> bool:
    """Whether the latest user turn, or the one it answers, asks for a test.

    The turn before counts too: "change it to 30 and test it on order-api"
    gets a confirmation question first, and the user's "yes" must still
    unlock the dry-run.
    """
    user_turns = [m for m in messages if getattr(m, "type", None) == "human"]
    return any(
        _TEST_INTENT_RE.search(_CHECK_CONTEXT_RE.sub("", _text(m))) for m in user_turns[-2:]
    )


def _dry_run_status(result: ToolMessage | Command) -> str | None:
    """The `status` of a successful dry_run_check result, if any."""
    if not isinstance(result, ToolMessage) or result.status == "error":
        return None
    content = result.content
    if isinstance(content, list):
        content = "".join(
            block.get("text", "") if isinstance(block, dict) else str(block)
            for block in content
        )
    try:
        payload = json.loads(content)
    except (TypeError, ValueError):
        return None
    status = payload.get("status") if isinstance(payload, dict) else None
    return status if status in _RESULT_STATUSES else None


def _tool_name(tool: object) -> str:
    return tool if isinstance(tool, str) else getattr(tool, "name", "")


class DryRunStopMiddleware(AgentMiddleware):
    """Ends the check_authoring tool loop once a dry-run has a result.

    Smaller models (notably gpt-4o-mini) keep calling tools after
    dry_run_check has answered — re-running it, rewriting the rule until it
    passes, or listing checks — until LoopGuard and then the recursion limit
    end the turn with a fallback reply, despite prompt and tool-result
    instructions to stop. Once a dry-run returns passed / failed /
    not-applicable, every later model call this turn gets no tools, so the
    model's only move is the final ChatResponse.

    The same happens after _MAX_DRY_RUNS dry-run attempts or _MAX_TOOL_CALLS
    tool calls without a result — e.g. when no component was named and the
    model guesses entity refs that don't exist — so the turn still ends with
    a drafted check instead of the recursion-limit fallback.
    """

    def __init__(self, tools_without_test: frozenset[str] = frozenset()) -> None:
        """``tools_without_test``: tools kept on turns that don't ask for a
        test — e.g. ``list_fact_schemas`` when no fact table was forwarded."""
        super().__init__()
        self._tools_without_test = tools_without_test
        self._tools_off = False
        self._dry_runs = 0
        self._tool_calls = 0

    async def awrap_tool_call(
        self,
        request: ToolCallRequest,
        handler: Callable[[ToolCallRequest], Awaitable[ToolMessage | Command]],
    ) -> ToolMessage | Command:
        result = await handler(request)
        self._tool_calls += 1
        if request.tool_call.get("name") == "dry_run_check":
            self._dry_runs += 1
            status = _dry_run_status(result)
            if status:
                self._stop(f"dry-run returned {status}")
        if self._dry_runs >= _MAX_DRY_RUNS:
            self._stop(f"{self._dry_runs} dry-run attempts")
        elif self._tool_calls >= _MAX_TOOL_CALLS:
            self._stop(f"{self._tool_calls} tool calls")
        return result

    def _stop(self, reason: str) -> None:
        if not self._tools_off:
            logger.info("DryRunStop: %s — tools off for this turn", reason)
            self._tools_off = True

    async def awrap_model_call(
        self,
        request: ModelRequest,
        handler: Callable[[ModelRequest], Awaitable[ModelResponse]],
    ) -> ModelResponse:
        if self._tools_off and request.tools:
            request = request.override(tools=[])
        if request.tools and not _asked_to_test(request.messages):
            request = request.override(
                tools=[t for t in request.tools if _tool_name(t) in self._tools_without_test],
            )
        if not request.tools:
            return await handler(request)

        # ProviderStrategy binds tools with strict=True, and OpenAI's strict
        # mode doesn't hold for parallel tool calls: gpt-4o-mini then emits
        # truncated arguments that the SDK's json.loads crashes the turn on.
        # Only set while tools are bound — OpenAI rejects the flag otherwise.
        settings = dict(request.model_settings)
        with_tools = request.override(
            model_settings={**settings, "parallel_tool_calls": False},
        )
        try:
            return await handler(with_tools)
        except json.JSONDecodeError as exc:
            # Safety net if the arguments are still malformed: retry once
            # with no tools so the model's only move is the final answer.
            logger.warning(
                "DryRunStop: model sent malformed tool arguments (%s) — "
                "retrying once without tools",
                exc,
            )
            self._stop("malformed tool arguments")
            return await handler(request.override(tools=[], model_settings=settings))
