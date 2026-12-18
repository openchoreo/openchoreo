# Copyright 2025 The OpenChoreo Authors
# SPDX-License-Identifier: Apache-2.0

import os
from functools import lru_cache
from typing import Any

from langchain.chat_models import init_chat_model
from langchain_core.language_models import BaseChatModel

from common.llm_auth import get_llm_api_key
from src.config import settings


def _is_openai_model(model_name: str) -> bool:
    provider = model_name.split(":", 1)[0].lower() if ":" in model_name else "openai"
    return provider == "openai"


def _has_base_url_override(kwargs: dict[str, Any]) -> bool:
    # ChatOpenAI itself falls back to OPENAI_API_BASE/OPENAI_BASE_URL when no
    # base_url kwarg is given, so those env vars can route elsewhere too.
    return bool(
        kwargs.get("base_url")
        or os.environ.get("OPENAI_API_BASE")
        or os.environ.get("OPENAI_BASE_URL")
    )


def _is_direct_openai(model_name: str, kwargs: dict[str, Any]) -> bool:
    # An OpenAI model with no base URL, so the traffic goes to OpenAI itself.
    return _is_openai_model(model_name) and not _has_base_url_override(kwargs)


def uses_openai_strict_output(model_name: str = settings.rca_model_name) -> bool:
    """Whether structured output can be requested in OpenAI strict mode.

    Only for direct OpenAI, the same traffic get_model() sends to the Responses API: a base_url
    may point at a gateway or an OpenAI-compatible server that does not support strict schemas.
    """
    return _is_direct_openai(model_name, {"base_url": settings.rca_llm_base_url})


@lru_cache
def get_model(
    model_name: str = settings.rca_model_name,
    api_key: str = settings.rca_llm_api_key,
    **kwargs: Any,
) -> BaseChatModel:
    # Route through an OpenAI-compatible proxy (the ai-gateway-agentgateway
    # module) when configured; the real provider key then lives at the gateway
    # so api_key may be a placeholder. Forward base_url only when set to leave
    # the direct-to-provider path unchanged.
    if settings.rca_llm_base_url and "base_url" not in kwargs:
        kwargs["base_url"] = settings.rca_llm_base_url
    # Force /v1/responses for direct OpenAI traffic only; a base_url override may point elsewhere.
    if _is_direct_openai(model_name, kwargs) and "use_responses_api" not in kwargs:
        kwargs["use_responses_api"] = True
    return init_chat_model(model=model_name, api_key=get_llm_api_key(settings, api_key), **kwargs)
