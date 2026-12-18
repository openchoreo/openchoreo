# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

import logging
from collections.abc import Awaitable, Callable
from typing import Any

from langchain.agents.middleware import (
    AgentMiddleware,
    AgentState,
    ModelRequest,
    ModelResponse,
    hook_config,
)
from langchain.agents.structured_output import StructuredOutputValidationError
from langchain.messages import AIMessage, HumanMessage, ToolMessage
from langgraph.runtime import Runtime

from src.agent.rca_output import correction_request
from src.models.rca_llm_schema import NO_ROOT_CAUSE_TOOL

logger = logging.getLogger(__name__)


class RCAFinishMiddleware(AgentMiddleware):
    """Make an RCA run finish with the found report or a report_no_root_cause call.

    - Ends the run once report_no_root_cause is called, even next to other tools (LangChain
      would otherwise give the model another turn).
    - Asks once per model call to correct an answer that is not in the response structure.
    """

    @hook_config(can_jump_to=["end"])
    async def abefore_model(
        self,
        state: AgentState,
        runtime: Runtime[Any],  # noqa: ARG002 - part of the hook's signature
    ) -> dict[str, Any] | None:
        # Only the turn just finished counts: the model's last message, followed by the
        # results of its tool calls. A later message, such as a correction request, means
        # the model must answer again.
        for message in reversed(state["messages"]):
            if isinstance(message, ToolMessage):
                continue
            if isinstance(message, AIMessage) and any(
                call["name"] == NO_ROOT_CAUSE_TOOL for call in message.tool_calls
            ):
                logger.info("%s was called with other tools; ending the run", NO_ROOT_CAUSE_TOOL)
                return {"jump_to": "end"}
            return None
        return None

    async def awrap_model_call(
        self,
        request: ModelRequest,
        handler: Callable[[ModelRequest], Awaitable[ModelResponse]],
    ) -> ModelResponse:
        try:
            return await handler(request)
        except StructuredOutputValidationError as e:
            logger.warning("RCA answer not in the response structure, asking once to correct it")
            correction = HumanMessage(correction_request(e.source))
            retry = await handler(
                request.override(messages=[*request.messages, e.ai_message, correction])
            )
            # Keep the rejected answer and the correction in the conversation.
            return ModelResponse(
                result=[e.ai_message, correction, *retry.result],
                structured_response=retry.structured_response,
            )
