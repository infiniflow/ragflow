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

The Go MCP runtime registers three tools. Calls run as the user selected by the endpoint's authentication mode and have a 60-second server-side timeout.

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
| `metadata_condition` | object | No | None | Filters chunks by document metadata using the `POST /api/v1/retrieval` shape: `logic` (`"and"` default, or `"or"`) and non-empty `conditions` (`name`, `comparison_operator`, optional `value`). |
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

## Tool discovery

`tools/list` returns the schemas above. Dataset and chat directories are read only when a tool needs them.

For the authoritative implementation, see the [Go tool schemas](https://github.com/infiniflow/ragflow/blob/main/internal/mcp/tools.json), [tool registration](https://github.com/infiniflow/ragflow/blob/main/internal/mcp/server.go), [service connector](https://github.com/infiniflow/ragflow/blob/main/internal/mcp/connector.go), [MCP protocol handler](https://github.com/infiniflow/ragflow/blob/main/internal/handler/mcp_server.go), and [retrieval result handler](https://github.com/infiniflow/ragflow/blob/main/internal/handler/mcp_retrieval.go).
