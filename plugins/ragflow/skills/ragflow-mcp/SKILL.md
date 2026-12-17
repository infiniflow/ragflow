---
name: ragflow-mcp
description: >-
  Connect an agent to RAGFlow over MCP and use its tools: ragflow_retrieval,
  ragflow_resolve_dataset, ragflow_list_datasets and ragflow_list_chats. Covers the /api/v1/mcp
  endpoint vs the optional MCP listener, host vs self-host authentication,
  Docker exposure, and retrieval parameters. Use when an agent should search
  RAGFlow datasets for grounded context.
---

# RAGFlow over MCP

References: `docs/develop/mcp/use_ragflow_as_mcp_server.md`,
`docs/develop/mcp/mcp_tools.md`, `docs/develop/mcp/mcp_client_example.md`.

## Endpoints

| Endpoint | Notes |
|----------|-------|
| `POST http://<host>:9380/api/v1/mcp` | Always on with the Go API. Streamable HTTP. Each client sends `Authorization: Bearer <RAGFlow API key>`. No SSE. |
| `http://<host>:9382/mcp` (optional listener) | Enable with `mcp.enabled` / `RAGFLOW_MCP_ENABLED=true`. Legacy SSE at `/sse` + `/messages/` if enabled. |

The plugin's `.mcp.json` points at `http://127.0.0.1:9380/api/v1/mcp` and
reads the key from `RAGFLOW_API_KEY`. Change the URL for a remote server.

## Listener auth modes

- `host`: every request authenticates as its own client (Bearer,
  `X-API-Key`, `Api-Key` or `api_key` headers). Prefer this when several
  people connect.
- `self-host` (default): all clients act as the user of
  `RAGFLOW_MCP_HOST_API_KEY`; startup fails if it is empty. Only for
  trusted clients.

In Docker, setting `RAGFLOW_MCP_HOST=0.0.0.0` alone does not publish the
listener. Ensure `SVR_MCP_PORT=9382` is set in `docker/.env` (it is in
the shipped file), then uncomment the MCP port mapping in
`docker/docker-compose.yml`
(`127.0.0.1:${SVR_MCP_PORT}:${RAGFLOW_MCP_PORT:-9382}`) so host port
9382 binds to localhost, and recreate the container
(`docker compose up -d --force-recreate`). Connect locally at
`http://127.0.0.1:9382/mcp`. In default self-host mode any client that
can reach the published port acts as the configured user; a TLS proxy
does not block that HTTP port. Only publish beyond localhost with
network restrictions, and for remote clients terminate TLS with a
reverse proxy or tunnel and point `.mcp.json` at an `https://` URL.
Keep keys out of command lines and committed files.

## Tools

- `ragflow_list_datasets(page=1, page_size<=100)`: one JSON object per line
  with `id`, `name`, `description`.
- `ragflow_list_chats(page=1, page_size<=100)`: same shape for chat
  assistants.
- `ragflow_resolve_dataset(name_hint?, question?, limit=5)` finds accessible dataset IDs. Supply a name or question.
- `ragflow_retrieval(question, dataset_ids?, search_all=false, document_ids?, page,
  page_size, similarity_threshold=0.2, vector_similarity_weight=0.3,
  keyword=false, top_k=1024, rerank_id?, compact=true, max_chars?)`: pass nonempty `dataset_ids` or explicitly set `search_all=true` without IDs. Returns JSON with `chunks`, `pagination` and
  `query_info`. `compact` is on by default (passages capped at 500 characters,
  page budget 1,600 characters). Full output requires explicitly setting
  `compact=false` and omitting `max_chars`.

## Using retrieval well

1. Resolve unknown IDs first. If no dataset matches, ask for clarification. Never expand an unsuccessful lookup into an all-dataset search.
2. Keep `page_size` at 50 or less; `page × page_size` must stay within the
   512-candidate rerank window.
3. Raise `similarity_threshold` if results are noisy; turn on `keyword` for
   exact identifiers.
4. Compact mode is on by default. If `pagination.truncated` is true, retry the same page with `compact=false` and omit `max_chars` for full text.
5. When answering, cite the document name from the top-level `source.document_name` if present; otherwise cite the `document_name` from each chunk.

Calls time out after 60 seconds on the server.
