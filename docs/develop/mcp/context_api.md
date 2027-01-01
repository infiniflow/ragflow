---
sidebar_position: 6
title: RAGFlow Context API
sidebar_label: RAGFlow Context API
slug: /context_api
sidebar_custom_props:
  categoryIcon: LucideLayers
---

# RAGFlow Context API

The Context API is a read-only surface over the agentic-retrieval tools that power smart-reasoning runs: chunk search, grep, deep reads, metadata selection, compiled knowledge-graph and navigation reads, ontology lookups, and action contracts. One operation registry in `internal/contextapi` defines each operation once and drives both its REST route and its MCP tool, so the two interfaces share the same input schema, authorization rules, and result format.

The Context API does not replace the existing retrieval API or the three core MCP tools. `/api/v1/retrieval`, `ragflow_retrieval`, `ragflow_list_datasets`, and `ragflow_list_chats` keep their current behavior. Context operations are additive and every operation is read-only.

## Endpoints

| Interface | Endpoint | Notes |
| --- | --- | --- |
| REST catalog | `GET /api/v1/context/capabilities` | Lists each operation's ID, summary, method, REST path, and MCP name. |
| REST operation | `POST /api/v1/context/knowledge/...` | JSON body carries the operation arguments. |
| MCP | `POST /api/v1/mcp` or the optional MCP listener | Every operation is registered as a `ragflow_context_*` tool alongside the three core tools. |

All operations run behind the same authentication as the route or MCP endpoint that receives them, with a 60-second server-side timeout on MCP calls. Desktop loopback requests use the local desktop owner identity.

## Operations

Each REST operation has an identical MCP tool. The MCP name replaces dots in the operation ID with underscores under the `ragflow_context_` prefix.

| Operation ID | REST route | MCP tool | Backing tool |
| --- | --- | --- | --- |
| `knowledge.search` | `POST /api/v1/context/knowledge/search` | `ragflow_context_knowledge_search` | `search_chunks` (hybrid keyword + vector) |
| `knowledge.search_bm25` | `POST /api/v1/context/knowledge/search_bm25` | `ragflow_context_knowledge_search_bm25` | `search_bm25_chunks` |
| `knowledge.search_semantic` | `POST /api/v1/context/knowledge/search_semantic` | `ragflow_context_knowledge_search_semantic` | `search_semantic_chunks` (vector-only) |
| `knowledge.grep` | `POST /api/v1/context/knowledge/grep` | `ragflow_context_knowledge_grep` | `grep_chunks` |
| `knowledge.chunks.read` | `POST /api/v1/context/knowledge/chunks/read` | `ragflow_context_knowledge_chunks_read` | `list_chunks` |
| `knowledge.metadata.query` | `POST /api/v1/context/knowledge/metadata/query` | `ragflow_context_knowledge_metadata_query` | `search_metadata` |
| `knowledge.graph.query` | `POST /api/v1/context/knowledge/graph/query` | `ragflow_context_knowledge_graph_query` | `graph_explore` |
| `knowledge.graph.outline` | `POST /api/v1/context/knowledge/graph/outline` | `ragflow_context_knowledge_graph_outline` | `graph_doc_outline` |
| `knowledge.navigation.route` | `POST /api/v1/context/knowledge/navigation/route` | `ragflow_context_knowledge_navigation_route` | `navigate_tree` |
| `knowledge.navigation.structure` | `POST /api/v1/context/knowledge/navigation/structure` | `ragflow_context_knowledge_navigation_structure` | `navigate_structure` |
| `knowledge.ontology.query` | `POST /api/v1/context/knowledge/ontology/query` | `ragflow_context_knowledge_ontology_query` | `search_ontology` |
| `knowledge.ontology.traverse` | `POST /api/v1/context/knowledge/ontology/traverse` | `ragflow_context_knowledge_ontology_traverse` | `traverse_ontology` |
| `knowledge.actions.contract` | `POST /api/v1/context/knowledge/actions/:action/contract` | `ragflow_context_knowledge_actions_contract` | `get_action_contract` |

The input schema of each operation is projected from the backing tool's declared parameter schema. Every dataset-scoped operation additionally requires `dataset_ids`; ontology operations require `model_id` and `knowledge_dataset_ids` (`model_version` is optional and defaults to the latest published version). For `knowledge.actions.contract`, REST callers put the action name in the path while MCP callers pass `action` in the arguments object; other operation arguments follow the required and optional fields declared by the backing tool's schema.

## Scope and authorization

Every call is authorized as the authenticated caller and fails closed:

- `dataset_ids` is required and accepts 1–10 dataset IDs. There is no conversation-bound default: the caller must hold `use` access to every dataset in one batch permission check. Ontology operations apply the same check to `knowledge_dataset_ids`.
- Documents named by `doc_scope`, `doc_id`, or `doc_ids` must exist and belong to one of the authorized datasets. A missing document returns `Resource not found`; a document owned by another dataset returns a forbidden error.
- When a credential carries no active tenant (for example standalone MCP credentials), the runtime derives the tool execution tenant from the first authorized dataset so agentic tools have a tenant to run in.

The operation registry is the single source of truth for the REST route, MCP name, summary, and JSON schema. MCP schema validation rejects malformed or incomplete arguments before the handler runs, while REST arguments are accepted as a JSON object and validated by the operation layer.

## Response format

REST responses use the standard RAGFlow envelope. `data` contains the operation result:

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "content_type": "text/xml",
    "content": "<search_results count=\"1\" ...>...</search_results>"
  }
}
```

`content_type` is `text/xml` for the XML tool documents, `application/json` for metadata results and knowledge-layer notices, and `text/plain` otherwise. Over MCP the same `content` string is returned as the tool's text result. Scope, authentication, and schema failures are MCP tool results with `isError: true`; REST writes the matching HTTP status and application error code.

## Examples

List the available operations and their MCP tool names:

```bash
curl -s http://127.0.0.1:9380/api/v1/context/capabilities \
  -H "Authorization: Bearer <RAGFLOW_API_KEY>"
```

Run a read-only grep over one authorized dataset:

```bash
curl -s -X POST http://127.0.0.1:9380/api/v1/context/knowledge/grep \
  -H "Authorization: Bearer <RAGFLOW_API_KEY>" \
  -H "Content-Type: application/json" \
  -d '{
    "dataset_ids": ["<DATASET_ID>"],
    "query": "verification token",
    "intent": "locate the verification token"
  }'
```

Deep-read the matched chunk:

```bash
curl -s -X POST http://127.0.0.1:9380/api/v1/context/knowledge/chunks/read \
  -H "Authorization: Bearer <RAGFLOW_API_KEY>" \
  -H "Content-Type: application/json" \
  -d '{
    "dataset_ids": ["<DATASET_ID>"],
    "doc_id": "<DOCUMENT_ID>",
    "anchor_chunk_ids": ["<CHUNK_ID>"]
  }'
```

Call the same operation over MCP (Streamable HTTP with JSON responses):

```bash
curl -s -X POST http://127.0.0.1:9380/api/v1/mcp \
  -H "Authorization: Bearer <RAGFLOW_API_KEY>" \
  -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  -d '{
    "jsonrpc": "2.0",
    "id": 1,
    "method": "tools/call",
    "params": {
      "name": "ragflow_context_knowledge_search",
      "arguments": {
        "dataset_ids": ["<DATASET_ID>"],
        "queries": ["verification token"],
        "intent": "find the verification token"
      }
    }
  }'
```

To connect a harness such as DeepSeek Harness (dsh) over Streamable HTTP, add one MCP client entry to the profile patch:

```yaml
- insert:
    - id: ragflow-context
      name: '@deepseek-ai/dsh-mcp-client'
      config:
        serverName: ragflow
        transport: streamable-http
        url: http://127.0.0.1:9380/api/v1/mcp
```

The server then lists sixteen tools: thirteen `ragflow_context_*` tools plus the three core tools. Harnesses may namespace the names (for example `mcp__ragflow__ragflow_context_knowledge_grep`). Send the RAGFlow API key as an `Authorization: Bearer <RAGFLOW_API_KEY>` header when the endpoint requires authentication.

## Boundaries

- The Context API is read-only. It does not create, update, or delete datasets, documents, chunks, ontology models, or memory entries, and it does not invoke actions or run an agent loop.
- Memory-context operations are not part of this surface.
- Existing naive retrieval endpoints and the three core MCP tools are unchanged.

For the implementation, see [`internal/contextapi`](https://github.com/infiniflow/ragflow/tree/main/internal/contextapi), the REST handler in [`internal/handler/context.go`](https://github.com/infiniflow/ragflow/blob/main/internal/handler/context.go), the route registration in [`internal/router/context.go`](https://github.com/infiniflow/ragflow/blob/main/internal/router/context.go), and the MCP projection in [`internal/mcp/server.go`](https://github.com/infiniflow/ragflow/blob/main/internal/mcp/server.go).
