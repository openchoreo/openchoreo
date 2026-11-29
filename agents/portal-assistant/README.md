# OpenChoreo Perch Agent

A read-only control-plane copilot service that consumes the openchoreo MCP server and answers user questions over a streaming NDJSON chat endpoint. Mutating tools are filtered out of the catalog and hard-refused by `WriteGuardMiddleware`; the agent can only inspect state, not change it.

## Status

V1 — backend only. The Backstage chat-view plugin is a follow-up workstream. Validate the service with `curl` against `/api/v1alpha1/portal-assistant/chat`.

## Endpoints

- `POST /api/v1alpha1/portal-assistant/chat` — NDJSON `StreamEvent` stream
- `POST /api/v1alpha1/portal-assistant/warmup` — Pre-warm the per-user MCP tool cache
- `POST /api/v1alpha1/portal-assistant/chat/confirm` — Save the check change on a confirm card the user clicked
- `GET  /health`

## Running locally

```bash
uv sync
uv run uvicorn src.main:app --port 8080
```

Required env vars:

- `PERCH_MODEL_NAME` — e.g. `openai:gpt-5`
- `PERCH_LLM_API_KEY`
- `JWT_JWKS_URL`, `JWT_ISSUER`, `JWT_AUDIENCE` — point at your IDP
- `OPENCHOREO_API_URL` — defaults to the in-cluster URL

See `src/config.py` for the full list.

## Check authoring (optional)

Check authoring chats use the check tools that Backstage's `mcp-actions` backend serves
(see `docs/scoring-compliance/check-authoring-mcp.md` in openchoreo/backstage-plugins).

- `BACKSTAGE_MCP_URL` — e.g. `http://backstage:7007/api/mcp-actions/v1/check-authoring`. Empty turns check authoring's tools off.
- `PORTAL_ASSISTANT_ACTION_SECRET` — signs confirm cards; at least 32 bytes. Set the same value on every
  replica; when empty, each process uses its own random secret, so a card only works on the replica that made it.
  A card confirmed again, after a restart or on another replica, saves nothing twice: a new check is
  saved under the card's id, so a repeat is refused, and an edit is refused once the check changed.

With the Helm chart, `BACKSTAGE_MCP_URL` comes from `portalAssistant.config.backstageMcpUrl`; left empty, it is the in-cluster Backstage Service when Backstage and Scorecards are enabled. Set `PORTAL_ASSISTANT_ACTION_SECRET` through `portalAssistant.extraEnvs`, using a `secretKeyRef`.
