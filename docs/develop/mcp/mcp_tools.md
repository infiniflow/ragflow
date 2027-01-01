---
sidebar_position: 4
title: RAGFlow MCP Tools
sidebar_label: RAGFlow MCP Tools
slug: /mcp_tools
sidebar_custom_props: {
  categoryIcon: LucideToolCase
}
---

# RAGFlow MCP Tools

The Go MCP runtime registers three core tools and, when the Context API runtime is attached, thirteen read-only context tools (`ragflow_context_*`). Calls run as the user selected by the endpoint's authentication mode and have a 60-second server-side timeout. The context tools and their REST counterparts are described under [Context tools](#context-tools-ragflow_context_).

## `ragflow_retrieval`

Retrieves relevant chunks from datasets available to the authenticated user. Calls that previously supplied only a question must now select datasets or request all accessible datasets explicitly. A document filter alone does not set the scope.

### Upgrading saved Agent canvases

When an Agent builds its tools, it refreshes the selected `ragflow_retrieval` description and input schema from the authorized server via `tools/list`. The client follows pagination cursors in the same session, rejects repeated cursors, and limits the combined tool catalog to 8 MiB. The model receives the scope rule in the tool description and both scope parameters. The server enforces the `oneOf` rule even when the Agent omits it from the model request. It leaves the saved canvas and tool selection unchanged. If discovery fails or the tool is unavailable, the Agent reports an error before invoking the model.

After upgrading, run an existing canvas with a known dataset and check the tool call for `dataset_ids`. Verify that the Agent reads shared citations from `source` and recognizes `pagination.truncated`. Update any custom prompts or external clients that still send only a question or assume full passages.

### Arguments

| Argument | Type | Required | Default | Valid values and behavior |
| --- | --- | --- | --- | --- |
| `question` | string | Yes | — | Query used for retrieval. |
| `dataset_ids` | array of strings | Unless searching all | — | Nonempty list of authorized dataset IDs. |
| `search_all` | boolean | No | `false` | Set to `true` only for an explicit cross-dataset request. Omit `dataset_ids` in that case. |
| `compact` | boolean | No | `true` | Keep chunk ID, document and dataset IDs and names, similarity, and up to the first 500 characters of each passage. |
| `shared_source` | boolean | No | `true` | Applies only when `compact=true`. If there are at least two hits and all hits share the same nonempty document and dataset IDs and names, read these four fields from the top-level `source` once. Otherwise read them from each chunk. |
| `max_chars` | integer | No | 1,600 in compact mode | Limit the entire JSON text to 512–100,000 Unicode code points, including escaping and metadata. |
| `document_ids` | array of strings | No | All documents in the selected datasets | Limits retrieval to the specified documents. |
| `page` | integer | No | `1` | Minimum `1`. |
| `page_size` | integer | No | `10` | From `1` through `100`; `50` or fewer is recommended to limit response size. |
| `similarity_threshold` | number | No | `0.2` | From `0.0` through `1.0`. |
| `vector_similarity_weight` | number | No | `0.3` | From `0.0` through `1.0`; controls the vector-similarity contribution relative to term similarity. |
| `keyword` | boolean | No | `false` | Enables keyword-based search when true. |
| `top_k` | integer | No | `1024` | From `1` through `1024`; maximum candidate count considered before ranking. |
| `rerank_id` | string | No | Empty | Optional reranking model ID. |

`page × page_size` must not exceed the fixed window of 512 rerank candidates. Requests beyond that window return an error.

For a single dataset or explicit all-dataset search, default hybrid retrieval boosts chunks whose document title or passage supports the extracted terms, matching both analyzer tokens and raw text so stemming stays consistent across engines. Direct matches, early mentions and matching section headings improve rank; chunks without lexical support keep their original similarity instead of being dropped. Explicit multi-ID searches promote the best qualifying hit from each selected dataset before pagination. Scores and thresholds use the original similarity. Pure vector searches and custom rerankers retain their own ranking.

Retrieval returns one JSON text block in `content[0].text`. Parse it once. It includes

- `chunks`: the retrieved chunks, supplemented with dataset names, document names, and, in full mode, available document metadata.
- `pagination`: `page`, `page_size`, `total_chunks`, and `total_pages`.
- `query_info`: the dataset count and an explanatory message on an empty all-dataset search. Full mode also includes the question, threshold, vector weight and keyword setting.

For example, call `ragflow_list_datasets` and read the `id` of a dataset named `Travel`. If that ID is `kb_01`, call `ragflow_retrieval` with

```json
{"question":"Which receipts are required?","dataset_ids":["kb_01"],"compact":true,"max_chars":2000}
```

Compact mode or an explicit `max_chars` adds `returned_count`, `omitted_chunks` and `truncated` to `pagination`. A shortened passage sets `truncated` even if no whole chunks were omitted. Totals still describe the original search. For full text, repeat the same scoped query and page with `compact=false` and omit `max_chars`. This runs a fresh search. Changes in permissions, content or ranking can return different chunks. A retry cannot guarantee recovery of the original page. If the first passage and citation cannot fit, the tool returns an error. Compact mode keeps the largest leading set of up to three citations that fits with the first 80 characters of each passage (or the entire passage if shorter). It expands those passages using a common character cap before adding later hits in order. The budget applies to the JSON text, excluding transport framing.

## `ragflow_list_datasets`

Lists datasets available to the authenticated user in descending creation-time order.

| Argument | Type | Required | Default | Valid values and behavior |
| --- | --- | --- | --- | --- |
| `page` | integer | No | `1` | Minimum `1`. |
| `page_size` | integer | No | `100` | From `1` through `1000`, capped at 100 datasets per call. |

The tool returns one text content item containing one JSON object per line. Each object contains `id`, `name`, and `description`. The text is empty when no datasets are available.

## `ragflow_list_chats`

Lists chat assistants available to the authenticated user in descending creation-time order.

| Argument | Type | Required | Default | Valid values and behavior |
| --- | --- | --- | --- | --- |
| `page` | integer | No | `1` | Minimum `1`. |
| `page_size` | integer | No | `30` | From `1` through `100`. |

The tool returns one text content item containing one JSON object per line. Each object contains `id`, `name`, and `description`. The text is empty when no chat assistants are available.

## Context tools (`ragflow_context_*`)

The server also exposes the read-only Context API over the agentic-retrieval tools that power smart-reasoning runs: chunk search, grep, deep reads, metadata selection, compiled knowledge-graph and navigation reads, ontology lookups, and action contracts. One operation registry in `internal/contextapi` defines each operation once and drives both its REST route and its MCP tool, so the two interfaces share the same input schema, authorization rules, and result format. Context operations are additive; `/api/v1/retrieval`, `ragflow_retrieval`, `ragflow_list_datasets`, and `ragflow_list_chats` keep their current behavior.

### Endpoints

| Interface | Endpoint | Notes |
| --- | --- | --- |
| REST catalog | `GET /api/v1/context/capabilities` | Lists each operation's ID, summary, method, REST path, and MCP name. |
| REST operation | `POST /api/v1/context/knowledge/...` | JSON body carries the operation arguments. |
| MCP | `POST /api/v1/mcp` or the optional MCP listener | Every operation is registered as a `ragflow_context_*` tool alongside the three core tools. |

All operations run behind the same authentication as the route or MCP endpoint that receives them, with a 60-second server-side timeout on MCP calls. Desktop loopback requests use the local desktop owner identity.

### Operations

Each REST operation has an identical MCP tool, advertised with `readOnlyHint: true` and the same input schema. The MCP name replaces dots in the operation ID with underscores under the `ragflow_context_` prefix.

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

### Arguments, scope, and authorization

Every call is authorized as the authenticated caller and fails closed:

- `dataset_ids` is required and accepts 1–10 dataset IDs. There is no conversation-bound default: the caller must hold `use` access to every dataset in one batch permission check. Ontology operations apply the same check to `knowledge_dataset_ids`.
- Documents named by `doc_scope`, `doc_id`, or `doc_ids` must exist and belong to one of the authorized datasets. A missing document returns `Resource not found`; a document owned by another dataset returns a forbidden error.
- When a credential carries no active tenant (for example standalone MCP credentials), the runtime derives the tool execution tenant from the first authorized dataset so agentic tools have a tenant to run in.

The operation registry is the single source of truth for the REST route, MCP name, summary, and JSON schema. MCP schema validation rejects malformed or incomplete arguments before the handler runs, while REST arguments are accepted as a JSON object and validated by the operation layer.

### Response format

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

### Examples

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

### Boundaries

- The Context API is read-only. It does not create, update, or delete datasets, documents, chunks, ontology models, or memory entries, and it does not invoke actions or run an agent loop.
- Memory-context operations are not part of this surface.
- Existing naive retrieval endpoints and the three core MCP tools are unchanged.

For the Context API implementation, see [`internal/contextapi`](https://github.com/infiniflow/ragflow/tree/main/internal/contextapi), the REST handler in [`internal/handler/context.go`](https://github.com/infiniflow/ragflow/blob/main/internal/handler/context.go), the route registration in [`internal/router/context.go`](https://github.com/infiniflow/ragflow/blob/main/internal/router/context.go), and the MCP projection in [`internal/mcp/server.go`](https://github.com/infiniflow/ragflow/blob/main/internal/mcp/server.go).

## Tool discovery

`tools/list` returns the schemas above. Dataset and chat directories are read only when a tool needs them.

For the authoritative implementation, see the [Go tool schemas](https://github.com/infiniflow/ragflow/blob/main/internal/mcp/tools.json), [tool registration](https://github.com/infiniflow/ragflow/blob/main/internal/mcp/server.go), [service connector](https://github.com/infiniflow/ragflow/blob/main/internal/mcp/connector.go), [MCP protocol handler](https://github.com/infiniflow/ragflow/blob/main/internal/handler/mcp_server.go), [retrieval result handler](https://github.com/infiniflow/ragflow/blob/main/internal/handler/mcp_retrieval.go), and the [Context API registry](https://github.com/infiniflow/ragflow/blob/main/internal/contextapi/registry.go).
