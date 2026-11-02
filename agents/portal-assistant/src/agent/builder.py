# Copyright 2026 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

"""Compiles the LangChain agent for one chat turn.

Owns:
- per-case recursion-limit caps + tool allowlists,
- the cached system-prompt render (which also computes per-tool
  required-field maps and the rca-available flag),
- the agent assembly itself (model + tools + middleware + structured
  output).

Pulled out of the old ``agent.py`` so the streaming orchestrator can
import a single, well-scoped factory. No behaviour change vs. the
pre-split implementation — this is a file-move only.
"""

from __future__ import annotations

import json
import logging
import re
from collections import OrderedDict
from typing import Any

from langchain.agents import create_agent
from langchain.agents.middleware import SummarizationMiddleware
from langchain.agents.structured_output import ProviderStrategy
from langchain_core.runnables import Runnable, RunnableConfig

from common.auth.bearer import BearerTokenAuth
from src.agent.middleware import (
    DryRunStopMiddleware,
    EmptyResultGuardMiddleware,
    LoggingMiddleware,
    LoopGuardMiddleware,
    OutputTransformerMiddleware,
    ToolErrorHandlerMiddleware,
    WriteGuardMiddleware,
)
from src.agent.tool_registry import is_mutating
from src.clients import get_model, get_tools_for_user
from src.config import settings
from src.models import ChatResponse
from src.templates import render

logger = logging.getLogger(__name__)


# Per-case recursion-limit cap. langgraph's ``recursion_limit`` counts graph
# supersteps — each model call + each tool node visit ticks the counter.
# A single-tool turn ≈ 3 supersteps; a 3-tool turn ≈ 7. Capping per-case
# guarantees worst-case per-turn latency: even if the model loops on a
# tool, the graph hard-stops at the cap and emits a final answer.
#
# Default 30 (the langgraph default we used everywhere before per-case caps)
# is preserved for unknown / missing case_type so the generic FAB and any
# future case keep working without code change.
_DEFAULT_RECURSION_LIMIT = 30
# langgraph counts every node visit, not every model call. With 5
# middleware nodes (Logging / LoopGuard / EmptyResultGuard /
# WriteGuard / ToolErrorHandler) + agent node + tool node, one tool
# cycle is roughly 4-6 supersteps. So the per-case caps below
# translate to:
#   build_failure (15)  ≈ 3 tool cycles + final reply, ~5 supersteps
#                         of headroom over the observed max from a
#                         2026-05-15 N=5 bench (build_failure with 3
#                         tools occasionally needs 11+ supersteps).
#   runtime_debug (15)  ≈ 3 tool cycles + final reply, more headroom
#                         because the path lacks build_failure's
#                         Phase A discovery step.
# (EmptyResultGuard short-circuits the empty-data loop separately, so
#  this cap is the safety net for non-empty-but-unproductive iteration.)
#
# Operators can override the per-case map globally via the
# ``PORTAL_ASSISTANT_RECURSION_LIMIT`` env var (chart value
# ``portalAssistant.config.recursionLimit``). When that env var is non-zero
# it wins over both ``_DEFAULT_RECURSION_LIMIT`` and the map below.
_RECURSION_LIMIT_FOR_CASE: dict[str, int] = {
    "build_failure": 15,
    "runtime_debug": 20,
    "dependency_pending": 20,
    # check_authoring loops over the Backstage check tools: look up fact
    # schemas / entity facts, then dry-run and fix the draft. 25 leaves
    # room for ~4 tool cycles (e.g. facts → dry-run → fix → dry-run) plus
    # the final reply.
    "check_authoring": 25,
}


# Per-case tool allowlists. The MCP catalog ships ~100 tools across the
# openchoreo + observability + rca servers; passing all of them in every
# turn's context bloats the LLM input by 10k+ tokens AND tempts smaller
# models to loop on unrelated read tools. Per-case filtering keeps the
# agent narrowly focused: the build-failure flow doesn't see component
# create tools, the create flow doesn't see log queries, etc.
#
# Conventions:
# - Set is the EXACT tool name (no glob). Names of tools that don't exist
#   in the current MCP catalog are silently ignored at filter time.
# - Add a tool here only if a prompt block actually instructs the agent
#   to call it.
# - Unknown / missing case_type → no filtering (full catalog), so the
#   generic FAB and any future case keep working without code change.
_TOOLS_FOR_CASE: dict[str, set[str]] = {
    "build_failure": {
        # Run enumeration — used when the user opens Perch on the
        # Build tab without a specific failed run pinned ("show me the
        # recent runs and tell me which to investigate"). For per-run
        # investigations, scope.runName is set and the agent skips the
        # list call.
        "list_workflow_runs",
        # Phase A — config inspection
        "get_workflow_run",
        "get_workflow",
        # Phase B — log inspection (try in order: live pod logs → events →
        # OpenSearch fallback). Live logs + events come from the build plane
        # directly and work even when OpenSearch hasn't indexed anything yet.
        "get_workflow_run_logs",
        "get_workflow_run_events",
        "query_workflow_logs",
    },
    "runtime_debug": {
        # Tier 1 — direct observer queries (logs side)
        "query_component_logs",
        "query_resource_metrics",
        "query_http_metrics",
        "query_alerts",
        "query_incidents",
        # Tier 1 — direct observer queries (traces side). The unified
        # branch pivots between the two via trace_id correlation, so
        # both halves of the tool catalogue must be present.
        "query_traces",
        "query_trace_spans",
        "get_span_details",
        # Tier 1 — platform topology. Lets the agent name the *originating*
        # component when prefetched logs only carry the proxying frontend's
        # connection-refused line. Without these, Perch can quote the symptom
        # ("can't reach localhost:8080") but can't enumerate siblings in the
        # project to identify which one is actually down.
        "list_components",
        "get_component",
        "list_release_bindings",
        "get_release_binding",
        # Deployment health — when a deploy is Failed/unhealthy the cause is
        # usually in the rendered K8s resources, not the log pipeline (a
        # crashlooping / image-pull-failing pod never emits an app log, so
        # query_component_logs comes back empty). get_resource_tree returns the
        # RenderedRelease (rendered manifests + per-resource health) + live
        # nodes; events/logs drill into the specific failing resource.
        "get_resource_tree",
        "get_resource_events",
        "get_resource_logs",
        # Tier 2 — rca escalation
        "list_rca_reports",
        "get_rca_report",
        "analyze_runtime_state",
    },
    "dependency_pending": {
        # Topology — locate the dependent binding and the down dependency.
        # The dependent's pendingConnections name the target component; the
        # binding/component getters explain whether the target is
        # undeployed, not-ready, or missing an endpoint.
        "list_components",
        "get_component",
        "list_release_bindings",
        "get_release_binding",
        # Why is the dependency down? — when the target IS deployed but not
        # ready (crashlooping, erroring), its logs / active incidents carry
        # the root cause behind the unresolved connection.
        "query_component_logs",
        "query_incidents",
        # Deployment status — when the target dependency IS deployed, drill
        # into its rendered release + live data-plane resources directly.
        # get_resource_tree returns the RenderedRelease (rendered manifests +
        # per-resource health) alongside the live K8s nodes; get_resource_events
        # surfaces scheduling/startup failures on a specific rendered resource;
        # get_resource_logs pulls a pod's container logs straight from the data
        # plane (works before observability has indexed anything).
        "get_resource_tree",
        "get_resource_events",
        "get_resource_logs",
    },
    # check_authoring uses only the read-only check tools served by
    # Backstage's mcp-actions backend (the "backstage" MCP server); no
    # OpenChoreo tool is needed. The write tools (create / update / publish
    # / unpublish_check) are dropped by the read-only layer of
    # _filter_tools_for_case regardless of this list.
    "check_authoring": {
        "list_checks",
        "get_check",
        "list_fact_schemas",
        "get_entity_facts",
        "dry_run_check",
        "validate_check",
    },
}


def _filter_tools_for_case(tools: list[Any], case_type: str | None) -> list[Any]:
    """Restrict the LLM's tool catalog.

    Two layers:
      1. The agent is read-only — drop every mutating tool unconditionally.
         The catalog the LLM sees never contains a write tool, so it cannot
         even attempt to call one. ``WriteGuardMiddleware`` is the backstop
         in case a misclassification slips one through.
      2. Per-case allowlists narrow the catalog further so the prompt
         stays focused. No-op when ``case_type`` is missing or unknown.
    """
    tools = [t for t in tools if not is_mutating(t)]
    if not case_type:
        return tools
    allowed = _TOOLS_FOR_CASE.get(case_type)
    if allowed is None:
        return tools
    return [t for t in tools if t.name in allowed]


def _check_tools_without_test(scope: dict[str, Any] | None) -> frozenset[str]:
    """check_authoring tools a turn keeps without the user asking for a test.

    ``validate_check`` always: every drafted or edited rule is validated
    before it is shown. Also the fact list when the launcher didn't forward
    one, and the saved check when an edit chat didn't receive its rule.
    """
    scope = scope or {}
    tools = {"validate_check"}
    if not scope.get("available_fact_retrievers"):
        tools.add("list_fact_schemas")
    if scope.get("check_id") and not scope.get("current_rule"):
        tools.add("get_check")
    return frozenset(tools)


def _narrow_tools_for_edit(tools: list[Any], scope: dict[str, Any] | None) -> list[Any]:
    """Keep only ``dry_run_check`` and ``validate_check`` when a
    check_authoring chat edits a check.

    The edit launcher already forwards the current rule and the live fact
    table, so the list / lookup tools only feed gpt-4o-mini's habit of
    calling them anyway (list_checks, list_fact_schemas, guessed
    get_entity_facts) despite the prompt's "no tools" step. ``get_check``
    stays as the fallback when ``current_rule`` didn't arrive.
    """
    if not scope or scope.get("case_type") != "check_authoring" or not scope.get("check_id"):
        return tools
    allowed = {"dry_run_check", "validate_check"}
    if not scope.get("current_rule"):
        allowed.add("get_check")
    return [t for t in tools if t.name in allowed]


# Bounded LRU cache for the rendered system prompt. Keyed by
# (case_type, scope_fingerprint, tools_fingerprint). Rendering the
# perch_prompt.j2 template plus the ``_required_fields_for`` schema
# walk is ~20-50 ms per turn; on the same chat session (stable scope
# + tools) the second turn onwards hits this cache and pays ~0 ms.
#
# Safe to share across users because the value (a string) carries no
# auth: tool *names* and the user's *scope hints* are not secrets, and
# the per-user auth is enforced separately when the actual tools are
# invoked. The tools_fingerprint also varies per-user (because the MCP
# tools cache is per-user-per-token), so users with different tool sets
# naturally key into different cache entries.
_PROMPT_CACHE_MAX = 32
_prompt_cache: OrderedDict[tuple[str, str, tuple[str, ...]], str] = OrderedDict()


def _scope_fingerprint(scope: dict[str, Any] | None) -> str:
    if not scope:
        return ""
    # ``default=str`` so non-string leaves (list[str] for log_levels,
    # numbers, etc.) hash deterministically. sort_keys for stability.
    return json.dumps(scope, sort_keys=True, default=str)


def _tools_fingerprint(tools: list[Any]) -> tuple[str, ...]:
    return tuple(sorted(t.name for t in tools))


def _rule_leaf_values(node: Any) -> list[str]:
    """String/number ``value``s of a json-rules-engine conditions tree.

    Booleans are skipped — "true"/"false" rarely appear in check text, and
    matching them would only add noise.
    """
    values: list[str] = []
    if isinstance(node, list):
        for item in node:
            values.extend(_rule_leaf_values(item))
    elif isinstance(node, dict):
        if "fact" in node and "value" in node:
            raw = node["value"]
            for v in raw if isinstance(raw, list) else [raw]:
                if isinstance(v, (str, int, float)) and not isinstance(v, bool):
                    values.append(str(v))
        else:
            for child in node.values():
                values.extend(_rule_leaf_values(child))
    return values


def _describe_conditions(node: Any) -> str:
    """Render a json-rules-engine conditions tree as one exact line.

    e.g. ``{"all": [{"fact": "f", "operator": "equal", "value": false}]}``
    becomes: f equal false, each part in backticks. Nested groups are
    parenthesised.
    """
    if isinstance(node, dict):
        if "fact" in node:
            value = json.dumps(node.get("value"))
            if isinstance(node.get("value"), str):
                value = node["value"]
            return f"`{node['fact']}` `{node.get('operator', '?')}` `{value}`"
        for key, joiner in (("all", " AND "), ("any", " OR ")):
            if isinstance(node.get(key), list):
                parts = [_describe_conditions(c) for c in node[key]]
                parts = [f"({p})" if (" AND " in p or " OR " in p) else p for p in parts]
                return joiner.join(parts) or "(empty)"
        if "not" in node:
            return f"NOT ({_describe_conditions(node['not'])})"
        if "condition" in node:
            return f"condition `{node['condition']}`"
    return json.dumps(node)


def _current_rule_summary(scope: dict[str, Any]) -> str | None:
    """The edited check's current rule as an exact one-line summary.

    Small models describe a different rule than the one forwarded (e.g.
    one taken from the user's request or a prompt example), so the prompt
    hands them this line to copy verbatim.
    """
    try:
        rule = json.loads(scope.get("current_rule") or "")
    except (TypeError, ValueError):
        return None
    if isinstance(rule, dict) and set(rule) == {"conditions"}:
        rule = rule["conditions"]
    return _describe_conditions(rule)


def _rule_value_mentions(scope: dict[str, Any]) -> list[dict[str, Any]]:
    """Which of the edited check's text fields mention a current rule value.

    Small models skip comparing the check's name/description/solution with
    an edited rule, so the CHECK AUTHORING prompt states these matches as
    facts: e.g. a Name "At least 1 approval" mentions the rule's ``1``.
    """
    try:
        rule = json.loads(scope.get("current_rule") or "")
    except (TypeError, ValueError):
        return []
    values = list(dict.fromkeys(_rule_leaf_values(rule)))
    mentions = []
    for label, key in (
        ("Name", "check_name"),
        ("Description", "check_description"),
        ("How to pass", "check_solution"),
    ):
        text = scope.get(key) or ""
        found = [
            v for v in values
            if re.search(rf"(?<![\w.]){re.escape(v)}(?![\w.])", text, re.IGNORECASE)
        ]
        if found:
            mentions.append({"field": label, "values": found})
    return mentions


def _get_or_render_prompt(
    *,
    case_type: str | None,
    scope: dict[str, Any] | None,
    tools: list[Any],
    tools_by_name: dict[str, Any],
) -> str:
    key = (case_type or "", _scope_fingerprint(scope), _tools_fingerprint(tools))
    cached = _prompt_cache.get(key)
    if cached is not None:
        _prompt_cache.move_to_end(key)
        return cached

    # Catalog is read-only after _filter_tools_for_case, so every tool here
    # is a read tool.
    read_tool_names = sorted(t.name for t in tools)
    rca_tools_available = any(
        name in tools_by_name
        for name in ("analyze_runtime_state", "list_rca_reports", "get_rca_report")
    )

    template_context: dict[str, Any] = {
        "read_tools": read_tool_names,
        "rca_tools_available": rca_tools_available,
    }
    if scope:
        template_context["scope"] = scope
        if scope.get("check_id"):
            template_context["rule_value_mentions"] = _rule_value_mentions(scope)
            template_context["current_rule_summary"] = _current_rule_summary(scope)

    rendered = render("prompts/perch_prompt.j2", template_context)
    _prompt_cache[key] = rendered
    while len(_prompt_cache) > _PROMPT_CACHE_MAX:
        _prompt_cache.popitem(last=False)
    return rendered


async def _build_agent(
    token: str,
    scope: dict[str, Any] | None,
    *,
    user_sub: str = "",
    backstage_token: str | None = None,
) -> tuple[Runnable, list[Any], dict[str, Any]]:
    """Construct a LangChain agent bound to all openchoreo MCP tools the user is
    authorized for. Returns (runnable, tools, tools_by_name) — both
    ``tools`` and the ``tools_by_name`` index are returned so the caller
    can look up is_mutating by name without rebuilding the dict.

    ``user_sub`` keys an in-process tool-schema cache (5-min TTL). On a warm
    cache, this skips ~6-9 s of list_tools round-trips against the 3 MCP
    servers. Pass an empty string to bypass the cache (e.g. lifespan probe).

    ``backstage_token`` binds the Backstage check tools to the signed-in
    user in check_authoring chats, the only case that uses them; other
    chats keep the cached tools on the static read-only token.
    """
    case_type = (scope or {}).get("case_type")
    backstage_auth = (
        BearerTokenAuth(backstage_token)
        if backstage_token and case_type == "check_authoring"
        else None
    )
    all_tools = await get_tools_for_user(
        user_sub, BearerTokenAuth(token), backstage_auth,
    )
    if case_type == "check_authoring" and scope.get("check_id"):
        # Shows which check an edit chat targets and the rule it received,
        # so a wrong "Current rule" can be traced to the input or the model.
        logger.info(
            "Editing check %s; current_rule=%r",
            scope.get("check_id"),
            (scope.get("current_rule") or "<missing>")[:300],
        )
    tools = _narrow_tools_for_edit(_filter_tools_for_case(all_tools, case_type), scope)
    if case_type and len(tools) != len(all_tools):
        logger.info(
            "Filtered tools for case_type=%s: %d → %d tools",
            case_type, len(all_tools), len(tools),
        )
    else:
        logger.debug("MCP returned %d tools (user_sub=%s)", len(tools), user_sub or "<none>")
    tools_by_name = {t.name: t for t in tools}

    middleware: list[Any] = [
        LoggingMiddleware(),
        LoopGuardMiddleware(),
        # EmptyResultGuard short-circuits repeated empty observability
        # queries (the dominant cost on runtime_debug turns when the
        # target has no recent activity). Sits before WriteGuard /
        # ToolError so the synthetic refusal lands in the model's next
        # prompt unmodified.
        EmptyResultGuardMiddleware(),
        # OutputTransformer compresses observability tool responses
        # (logs/traces/spans) into compact markdown tables before the
        # LLM ever sees them — benchmarked at ~60% token reduction
        # across the three shapes. Sits AFTER EmptyResultGuard so empty
        # short-circuits don't pay the render cost, and BEFORE
        # WriteGuard so refusals land on raw input unmodified.
        OutputTransformerMiddleware(),
        # WriteGuard runs before ToolErrorHandler so blocked writes surface as
        # errors the model can recover from, instead of being swallowed.
        WriteGuardMiddleware(tools_by_name=tools_by_name),
        ToolErrorHandlerMiddleware(),
    ]
    if case_type == "check_authoring":
        # Outermost, so it sees dry_run_check's real result rather than a
        # LoopGuard short-circuit. Once a dry-run has answered, it takes the
        # tools away so the model must reply instead of looping.
        middleware.insert(0, DryRunStopMiddleware(_check_tools_without_test(scope)))
    model = get_model()
    middleware.append(SummarizationMiddleware(model=model, trigger=("fraction", 0.8)))

    # Render (or look up) the system prompt and the derived tool
    # annotations as one cached unit. Tool names + scope + case_type
    # fully determine the rendered string; on the same chat session the
    # second turn onwards hits the cache and skips both the Jinja2
    # render and the ``_required_fields_for`` schema walk.
    system_prompt = _get_or_render_prompt(
        case_type=case_type,
        scope=scope,
        tools=tools,
        tools_by_name=tools_by_name,
    )

    agent = create_agent(
        model=model,
        tools=tools,
        system_prompt=system_prompt,
        middleware=middleware,
        # ProviderStrategy uses the LLM provider's native structured-output
        # mode (OpenAI ``response_format={"type":"json_schema"}``, Anthropic
        # strict tools). The JSON emerges as STREAMING TEXT content, so
        # ``parser.push`` sees incremental bytes and ``pop_delta`` yields a
        # word-by-word ``message_chunk`` stream to the drawer.
        #
        # ToolStrategy used to wrap the answer in a final ChatResponse
        # tool-call; many providers buffer tool-call args and emit them
        # in larger chunks (or all-at-once), which collapsed the stream
        # into one big trailing flush. Same end state in the timeline,
        # but the user saw seconds of silence instead of live typing.
        # Mirrors what rca-agent has been doing successfully.
        response_format=ProviderStrategy(ChatResponse),
    )

    # langgraph recursion budget — see comments on _RECURSION_LIMIT_FOR_CASE
    # for sizing rationale. The order of precedence:
    #   1. ``settings.portal_assistant_recursion_limit`` (env / Helm chart override) when > 0
    #   2. The per-case map (build_failure / runtime_debug etc.)
    #   3. ``_DEFAULT_RECURSION_LIMIT`` for unknown case_types
    # A breached limit raises GraphRecursionError, which the outer error
    # handler in ``stream_chat`` translates into a recovery_with_fallback
    # reply (tool-less model call returning a generic answer).
    if settings.portal_assistant_recursion_limit > 0:
        recursion_limit = settings.portal_assistant_recursion_limit
    else:
        recursion_limit = _RECURSION_LIMIT_FOR_CASE.get(
            case_type or "", _DEFAULT_RECURSION_LIMIT
        )
    runnable_config: RunnableConfig = {"recursion_limit": recursion_limit}
    return agent.with_config(runnable_config), tools, tools_by_name
