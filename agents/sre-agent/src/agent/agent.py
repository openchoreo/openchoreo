# Copyright 2025 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

import asyncio
import json
import logging
import uuid
from collections.abc import AsyncIterator
from typing import Any

import httpx
from langchain.agents import create_agent
from langchain.agents.middleware import SummarizationMiddleware, TodoListMiddleware
from langchain.agents.structured_output import ProviderStrategy, StructuredOutputValidationError
from langchain_core.callbacks import BaseCallbackHandler, UsageMetadataCallbackHandler
from langchain_core.runnables import Runnable, RunnableConfig
from langchain_core.tools import BaseTool
from pydantic import BaseModel

from common.auth.bearer import BearerTokenAuth
from src.agent.middleware import (
    LoggingMiddleware,
    OutputTransformerMiddleware,
    RCAFinishMiddleware,
    ToolErrorHandlerMiddleware,
)
from src.agent.rca_output import (
    NO_ROOT_CAUSE,
    InvalidRCAOutput,
    build_alert_context,
    correction_request,
    to_rca_report,
)
from src.agent.stream_parser import ChatResponseParser
from src.agent.tool_registry import (
    OBSERVABILITY_TOOLS,
    OPENCHOREO_TOOLS,
    TOOL_ACTIVE_FORMS,
    TOOLS,
)
from src.auth import get_oauth2_auth
from src.clients import MCPClient, get_model, get_report_backend, uses_openai_strict_output
from src.config import settings
from src.extensions import apply_extensions
from src.helpers import AlertScope
from src.logging_config import request_id_context
from src.models import ChatResponse, RCAReport
from src.models.rca_llm_schema import found_report_schema
from src.models.rca_report import RootCauseIdentified
from src.models.remediation_result import RemediationResult
from src.templates import render

logger = logging.getLogger(__name__)


class Agent:
    def __init__(
        self,
        *,
        name: str,
        template: str,
        tools: set[str],
        middleware: list[type],
        response_format: type[BaseModel] | dict[str, Any],
        recursion_limit: int,
        use_summarization: bool = False,
        strict_output: bool = False,
        local_tools: list[BaseTool] | None = None,
    ):
        self.name = name
        self.template = template
        self.tools = tools
        # A model class, or a JSON schema dict (then structured_response is a dict).
        self.response_format = response_format
        # Ask the provider to enforce the schema (OpenAI strict mode); None keeps its default.
        self.strict_output = strict_output or None
        # Tools defined in this service rather than served over MCP.
        self.local_tools = local_tools or []
        self.recursion_limit = recursion_limit
        self.model = get_model()
        self._middleware_classes = middleware
        self._use_summarization = use_summarization

    async def create(
        self,
        auth: httpx.Auth,
        usage_callback: BaseCallbackHandler | None = None,
        context: dict[str, Any] | None = None,
    ) -> tuple[Runnable, LoggingMiddleware | None]:
        tools: list[BaseTool] = []

        if self.tools:
            mcp_client = MCPClient(auth=auth)
            all_tools = await mcp_client.get_tools()
            tools = [t for t in all_tools if t.name in self.tools]
            logger.debug("Filtered to %d MCP tools: %s", len(tools), [t.name for t in tools])

            missing = self.tools - {t.name for t in tools}
            if missing:
                logger.warning(
                    "Requested MCP tools not found in the server catalog: %s",
                    sorted(missing),
                )

        extensions = await apply_extensions(self.name)
        tools = tools + extensions.tools + self.local_tools

        logger.debug("Total tools: %d — %s", len(tools), [t.name for t in tools])

        template_context = {
            "tools": tools,
            "observability_tools": [t for t in tools if t.name in OBSERVABILITY_TOOLS],
            "openchoreo_tools": [t for t in tools if t.name in OPENCHOREO_TOOLS],
            **extensions.prompt_context(),
        }
        if context:
            template_context.update(context)

        middleware = [m() for m in self._middleware_classes]
        if self._use_summarization:
            middleware.append(SummarizationMiddleware(model=self.model, trigger=("fraction", 0.8)))

        logging_mw = next((m for m in middleware if isinstance(m, LoggingMiddleware)), None)

        agent = create_agent(
            model=self.model,
            tools=tools,
            system_prompt=render(self.template, template_context),
            middleware=middleware,
            response_format=ProviderStrategy(self.response_format, strict=self.strict_output),
        )

        runnable_config: RunnableConfig = {"recursion_limit": self.recursion_limit}
        if usage_callback is not None:
            runnable_config["callbacks"] = [usage_callback]

        logger.info("Created agent with %d tools: %s", len(tools), [t.name for t in tools])
        return agent.with_config(runnable_config), logging_mw


# Strict structured output only where the API supports it (direct OpenAI).
_RCA_STRICT_OUTPUT = uses_openai_strict_output()

RCA_AGENT = Agent(
    name="rca",
    template="prompts/rca_agent_prompt.j2",
    tools={
        TOOLS.QUERY_COMPONENT_LOGS,
        TOOLS.QUERY_COMPONENT_EVENTS,
        TOOLS.QUERY_RESOURCE_METRICS,
        TOOLS.QUERY_TRACES,
        TOOLS.QUERY_TRACE_SPANS,
        TOOLS.LIST_COMPONENTS,
        TOOLS.GET_RELEASE_LINE,
        TOOLS.LIST_RELEASE_BINDINGS,
        TOOLS.GET_RELEASE_BINDING,
        TOOLS.GET_COMPONENT_RELEASE,
        TOOLS.GET_RESOURCE,
        TOOLS.LIST_RESOURCE_RELEASE_BINDINGS,
        TOOLS.GET_RESOURCE_RELEASE_BINDING,
    },
    middleware=[
        # First, so that a correction is a model call of its own for LoggingMiddleware.
        RCAFinishMiddleware,
        LoggingMiddleware,
        ToolErrorHandlerMiddleware,
        OutputTransformerMiddleware,
        TodoListMiddleware,
    ],
    # The structured output is the found report; "no root cause" is the NO_ROOT_CAUSE tool.
    # run_analysis turns either into an RCAReport (see src.models.rca_llm_schema).
    response_format=found_report_schema(strict=_RCA_STRICT_OUTPUT),
    strict_output=_RCA_STRICT_OUTPUT,
    local_tools=[NO_ROOT_CAUSE],
    recursion_limit=200,
    use_summarization=True,
)

REMED_AGENT = Agent(
    name="remediation",
    template="prompts/remed_agent_prompt.j2",
    tools={
        TOOLS.LIST_COMPONENTS,
        TOOLS.GET_COMPONENT,
        TOOLS.GET_RELEASE_LINE,
        TOOLS.LIST_WORKLOADS,
        TOOLS.GET_WORKLOAD,
        TOOLS.LIST_RELEASE_BINDINGS,
        TOOLS.GET_RELEASE_BINDING,
        TOOLS.GET_COMPONENT_RELEASE,
        TOOLS.GET_COMPONENT_RELEASE_SCHEMA,
        TOOLS.LIST_RESOURCE_RELEASE_BINDINGS,
        TOOLS.GET_RESOURCE_RELEASE_BINDING,
    },
    middleware=[
        LoggingMiddleware,
        ToolErrorHandlerMiddleware,
    ],
    response_format=RemediationResult,
    recursion_limit=50,
)

CHAT_AGENT = Agent(
    name="chat",
    template="prompts/chat_agent_prompt.j2",
    tools={
        TOOLS.QUERY_COMPONENT_LOGS,
        TOOLS.QUERY_RESOURCE_METRICS,
        TOOLS.QUERY_TRACES,
        TOOLS.QUERY_TRACE_SPANS,
        TOOLS.LIST_COMPONENTS,
    },
    middleware=[
        LoggingMiddleware,
        ToolErrorHandlerMiddleware,
        OutputTransformerMiddleware,
    ],
    response_format=ChatResponse,
    recursion_limit=50,
    use_summarization=True,
)


# Module-level semaphore for limiting concurrent analyses
_semaphore: asyncio.Semaphore | None = None


def _get_semaphore() -> asyncio.Semaphore:
    global _semaphore
    if _semaphore is None:
        _semaphore = asyncio.Semaphore(settings.max_concurrent_analyses)
    return _semaphore


async def stream_chat(
    messages: list[dict[str, str]],
    token: str,
    report_context: dict[str, Any] | None = None,
    scope: AlertScope | None = None,
) -> AsyncIterator[str]:
    request_id_context.set(f"msg_{uuid.uuid4().hex[:12]}")

    def emit(event: dict[str, Any]) -> str:
        return json.dumps(event) + "\n"  # Newline for ndjson

    try:
        agent, chat_logging = await CHAT_AGENT.create(
            auth=BearerTokenAuth(token),
            context={"scope": scope, "report_context": report_context},
        )

        agent_messages = list(messages)

        parser = ChatResponseParser()

        try:
            async for chunk, _ in agent.astream(
                {"messages": agent_messages},
                stream_mode="messages",
            ):
                # Skip ToolMessage chunks. AI chunks can't be told apart by content
                # type, since the OpenAI Responses API streams their content as a list.
                if getattr(chunk, "type", None) == "tool":
                    continue

                for block in chunk.content_blocks:
                    block_type = block.get("type")

                    if block_type == "tool_call_chunk":
                        tool_name = block.get("name")
                        args = block.get("args", "")
                        if tool_name:
                            active_form = TOOL_ACTIVE_FORMS.get(tool_name)
                            yield emit(
                                {
                                    "type": "tool_call",
                                    "tool": tool_name,
                                    "activeForm": active_form,
                                    "args": args,
                                }
                            )

                    elif block_type == "text":
                        text = block.get("text", "")
                        if text:
                            delta = parser.push(text)
                            if delta:
                                yield emit({"type": "message_chunk", "content": delta})
        except StructuredOutputValidationError:
            logger.warning("Structured output validation failed, using streamed content")

        if chat_logging and (summary := chat_logging.tool_call_summary()):
            logger.debug("Chat tool calls: %s", summary)

        # Emit actions event if actions exist
        if parser.actions:
            yield emit({"type": "actions", "actions": parser.actions})

        # Build done event with parsed response
        yield emit({"type": "done", "message": parser.message})

    except Exception as e:
        logger.error("Chat stream error: %s", e, exc_info=True)
        yield emit(
            {
                "type": "error",
                "message": f"An error occurred (request_id: {request_id_context.get()})",
            }
        )


async def run_analysis(
    report_id: str,
    alert_id: str,
    alert: Any,
    scope: AlertScope,
    meta: dict[str, Any] | None = None,
) -> None:
    # Set request_id in context for logging (use report_id as it's unique per request)
    request_id_context.set(report_id)

    semaphore = _get_semaphore()
    report_backend = get_report_backend()

    logger.info("Analysis task queued")

    async with semaphore:
        logger.info("Analysis task started")

        try:
            alert_context = build_alert_context(alert, scope)
            usage_callback = UsageMetadataCallbackHandler()

            rca_agent, rca_logging = await RCA_AGENT.create(
                auth=get_oauth2_auth(), usage_callback=usage_callback, context={"scope": scope}
            )

            content = render(
                "api/rca_request.j2",
                {"alert": alert, "meta": meta, "scope": scope},
            )

            rca_result = await asyncio.wait_for(
                rca_agent.ainvoke(
                    {
                        "messages": [
                            {
                                "role": "user",
                                "content": content,
                            }
                        ],
                    }
                ),
                timeout=settings.analysis_timeout_seconds,
            )

            try:
                rca_report: RCAReport = to_rca_report(rca_result, alert_context)
            except InvalidRCAOutput as e:
                # Once: continue the same conversation with the error, so the model can fix
                # its answer without redoing the investigation.
                logger.warning("RCA answer invalid, asking the model to correct it: %s", e)
                correction = {"role": "user", "content": correction_request(e)}
                messages = [*rca_result["messages"], correction]
                rca_result = await asyncio.wait_for(
                    rca_agent.ainvoke({"messages": messages}),
                    timeout=settings.analysis_timeout_seconds,
                )
                rca_report = to_rca_report(rca_result, alert_context)
            if rca_logging and (summary := rca_logging.tool_call_summary()):
                logger.debug("RCA tool calls: %s", summary)
            logger.info("RCA completed: usage=%s", usage_callback.usage_metadata)

            report_data = rca_report.model_dump()

            if settings.remed_agent and isinstance(rca_report.result, RootCauseIdentified):
                try:
                    logger.info("Running remediation agent")
                    remed_agent, remed_logging = await REMED_AGENT.create(
                        auth=get_oauth2_auth(),
                        usage_callback=usage_callback,
                        context={"scope": scope},
                    )

                    remed_result = await asyncio.wait_for(
                        remed_agent.ainvoke(
                            {
                                "messages": [
                                    {
                                        "role": "user",
                                        "content": rca_report.model_dump_json(
                                            exclude={
                                                "result": {
                                                    "recommendations": {
                                                        "observability_recommendations"
                                                    }
                                                }
                                            }
                                        ),
                                    }
                                ],
                            }
                        ),
                        timeout=settings.analysis_timeout_seconds,
                    )

                    remed_report: RemediationResult = remed_result["structured_response"]
                    if remed_logging and (summary := remed_logging.tool_call_summary()):
                        logger.debug("Remediation tool calls: %s", summary)
                    report_data["result"]["recommendations"]["recommended_actions"] = [
                        a.model_dump() for a in remed_report.recommended_actions
                    ]
                    logger.info("Remediation completed: usage=%s", usage_callback.usage_metadata)
                except Exception as e:
                    logger.error("Remediation agent failed, saving RCA report without it: %s", e)

            response = await report_backend.upsert_rca_report(
                report_id=report_id,
                alert_id=alert_id,
                status="completed",
                report=report_data,
                namespace=scope.namespace,
                project=scope.project,
                environment_uid=scope.environment_uid,
                project_uid=scope.project_uid,
            )
            logger.info(
                "Updated RCA report to completed: index=%s, status=%s",
                response.get("_index"),
                response.get("result"),
            )

        except asyncio.CancelledError:
            logger.warning("Analysis cancelled before completion")
            # Bounded best-effort: try to mark the report 'failed' so the
            # caller doesn't see it stuck in 'pending' forever, but DON'T
            # let a slow/hung backend block shutdown past
            # drain_background_tasks' cancel_wait. shield() keeps the
            # upsert running after we've received CancelledError;
            # wait_for() caps it so a wedged backend can't keep us alive.
            _SHUTDOWN_UPSERT_TIMEOUT = 5.0
            try:
                await asyncio.wait_for(
                    asyncio.shield(
                        report_backend.upsert_rca_report(
                            report_id=report_id,
                            alert_id=alert_id,
                            status="failed",
                            summary=f"Analysis cancelled during shutdown (report_id: {report_id})",
                            namespace=scope.namespace,
                            project=scope.project,
                            environment_uid=scope.environment_uid,
                            project_uid=scope.project_uid,
                        )
                    ),
                    timeout=_SHUTDOWN_UPSERT_TIMEOUT,
                )
            except asyncio.TimeoutError:
                logger.warning(
                    "Cancellation upsert exceeded %.1fs for report_id=%s; "
                    "report will remain in 'pending' state",
                    _SHUTDOWN_UPSERT_TIMEOUT,
                    report_id,
                )
            except Exception as update_error:
                logger.error("Failed to update status: %s", update_error, exc_info=True)
            raise

        except TimeoutError:
            logger.error(
                "Analysis timed out after %d seconds",
                settings.analysis_timeout_seconds,
            )
            try:
                await report_backend.upsert_rca_report(
                    report_id=report_id,
                    alert_id=alert_id,
                    status="failed",
                    summary=f"Analysis timed out (report_id: {report_id})",
                    namespace=scope.namespace,
                    project=scope.project,
                    environment_uid=scope.environment_uid,
                    project_uid=scope.project_uid,
                )
            except Exception as update_error:
                logger.error("Failed to update status: %s", update_error, exc_info=True)

        except Exception as e:
            logger.error("Analysis failed: error=%s", e, exc_info=True)
            try:
                await report_backend.upsert_rca_report(
                    report_id=report_id,
                    alert_id=alert_id,
                    status="failed",
                    summary=f"Analysis failed (report_id: {report_id})",
                    namespace=scope.namespace,
                    project=scope.project,
                    environment_uid=scope.environment_uid,
                    project_uid=scope.project_uid,
                )
            except Exception as update_error:
                logger.error("Failed to update status: %s", update_error, exc_info=True)
