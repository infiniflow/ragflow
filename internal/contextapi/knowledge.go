//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package contextapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/cloudwego/eino/components/tool"

	"ragflow/internal/agentic_rag"
)

const (
	knowledgePathPrefix = "/api/v1/context/knowledge"
	maxDatasetScopeSize = 10
)

// datasetOp describes one read-only knowledge operation scoped by
// dataset_ids. The input schema is derived from the backing agentic tool's
// Info so REST and MCP share one contract.
type datasetOp struct {
	id          string
	summary     string
	path        string
	description string
	tool        func(tenantID string, datasetIDs []string) tool.InvokableTool
	// docKeys name the arguments that carry document ids for scope validation.
	docKeys []string
}

// ontologyOp describes one knowledge-layer operation bound to a published
// ontology model and its compiled knowledge datasets.
type ontologyOp struct {
	id          string
	summary     string
	path        string
	description string
	tool        func() tool.InvokableTool
}

func knowledgeOperations() []Operation {
	ops := make([]Operation, 0, 13)
	for _, def := range []datasetOp{
		{
			id:          "knowledge.search",
			summary:     "Hybrid keyword+vector search over dataset chunks.",
			path:        knowledgePathPrefix + "/search",
			description: "Search authorized datasets with hybrid keyword+vector retrieval. Returns an XML <search_results> document; each <chunk> carries chunk_id, doc_id, dataset_id and a match snippet. Deep-read with knowledge.chunks.read.",
			tool: func(tenantID string, datasetIDs []string) tool.InvokableTool {
				return agentic_rag.NewSearchChunksTool(tenantID, datasetIDs)
			},
			docKeys: []string{"doc_scope"},
		},
		{
			id:          "knowledge.search_bm25",
			summary:     "Lexical BM25 search over dataset chunks.",
			path:        knowledgePathPrefix + "/search_bm25",
			description: "Lexical BM25 retrieval over authorized dataset chunks for keyword, entity and phrase queries. Returns the same XML <search_results> document as knowledge.search.",
			tool: func(_ string, datasetIDs []string) tool.InvokableTool {
				return agentic_rag.NewSearchBm25ChunksTool(datasetIDs)
			},
			docKeys: []string{"doc_scope"},
		},
		{
			id:          "knowledge.search_semantic",
			summary:     "Vector-only (dense) search over dataset chunks.",
			path:        knowledgePathPrefix + "/search_semantic",
			description: "Vector-only dense retrieval over authorized dataset chunks. Returns the same XML <search_results> document as knowledge.search.",
			tool: func(tenantID string, datasetIDs []string) tool.InvokableTool {
				return agentic_rag.NewSearchSemanticChunksTool(tenantID, datasetIDs)
			},
			docKeys: []string{"doc_scope"},
		},
		{
			id:          "knowledge.grep",
			summary:     "Regular-expression search over chunk content.",
			path:        knowledgePathPrefix + "/grep",
			description: "POSIX regular-expression search over chunk content in authorized datasets. Returns an XML <search_results> document with matching chunks and snippets.",
			tool: func(_ string, datasetIDs []string) tool.InvokableTool {
				return agentic_rag.NewGrepChunksTool(datasetIDs)
			},
			docKeys: []string{"doc_scope"},
		},
		{
			id:          "knowledge.chunks.read",
			summary:     "Read full chunk text for a document.",
			path:        knowledgePathPrefix + "/chunks/read",
			description: "Read the full original text of anchored chunks (optionally with neighbouring chunks) from one authorized document. Returns an XML <chunks> document.",
			tool: func(_ string, datasetIDs []string) tool.InvokableTool {
				return agentic_rag.NewListChunksTool(datasetIDs)
			},
			docKeys: []string{"doc_id"},
		},
		{
			id:          "knowledge.metadata.query",
			summary:     "Select documents by metadata filters.",
			path:        knowledgePathPrefix + "/metadata/query",
			description: "Select documents in authorized datasets by metadata conditions. Returns a JSON object with doc_ids and each matched document's metadata.",
			tool: func(tenantID string, datasetIDs []string) tool.InvokableTool {
				return agentic_rag.NewMetadataSearchTool(tenantID, datasetIDs)
			},
		},
		{
			id:          "knowledge.graph.query",
			summary:     "Walk the compiled knowledge graph for a question.",
			path:        knowledgePathPrefix + "/graph/query",
			description: "Seed the compiled knowledge graph of authorized datasets and walk relations relevant to the query. Returns an XML <kg_explore> document with entities, relations and source passages.",
			tool: func(tenantID string, datasetIDs []string) tool.InvokableTool {
				return agentic_rag.NewGraphExploreTool(tenantID, datasetIDs)
			},
			docKeys: []string{"doc_scope"},
		},
		{
			id:          "knowledge.graph.outline",
			summary:     "Read a document's compiled graph outline.",
			path:        knowledgePathPrefix + "/graph/outline",
			description: "Return the compiled graph skeleton (entities, relations and source passages) for up to three documents of authorized datasets. Returns an XML <kg_doc_outline> document.",
			tool: func(tenantID string, datasetIDs []string) tool.InvokableTool {
				return agentic_rag.NewGraphDocOutlineTool(tenantID, datasetIDs)
			},
			docKeys: []string{"doc_ids"},
		},
		{
			id:          "knowledge.navigation.route",
			summary:     "Route a question to documents via compiled navigation trees.",
			path:        knowledgePathPrefix + "/navigation/route",
			description: "Route a question or topic to the most relevant documents of authorized datasets using their compiled navigation trees. Returns an XML <tree_navigation> document with doc_ids and summaries.",
			tool: func(_ string, datasetIDs []string) tool.InvokableTool {
				return agentic_rag.NewNavigateTreeTool(datasetIDs)
			},
			docKeys: []string{"doc_scope"},
		},
		{
			id:          "knowledge.navigation.structure",
			summary:     "Read a document's compiled structure outline.",
			path:        knowledgePathPrefix + "/navigation/structure",
			description: "Drill into the compiled structure (outline / entities / relations) of one or more documents in authorized datasets, returning chunk pointers for knowledge.chunks.read. Returns an XML <structure_navigation> document.",
			tool: func(tenantID string, datasetIDs []string) tool.InvokableTool {
				return agentic_rag.NewNavigateStructureTool(tenantID, datasetIDs)
			},
			docKeys: []string{"doc_id", "doc_ids"},
		},
	} {
		ops = append(ops, newDatasetOperation(def))
	}
	for _, def := range []ontologyOp{
		{
			id:          "knowledge.ontology.query",
			summary:     "Query assertions from a published ontology model.",
			path:        knowledgePathPrefix + "/ontology/query",
			description: "Retrieve assertions matching a question from the knowledge layer compiled under a published ontology model. Optional typed constraints narrow the result. Returns an XML <ontology_result> document.",
			tool:        func() tool.InvokableTool { return agentic_rag.NewSearchOntologyTool() },
		},
		{
			id:          "knowledge.ontology.traverse",
			summary:     "Traverse compiled assertions along declared properties.",
			path:        knowledgePathPrefix + "/ontology/traverse",
			description: "Walk compiled assertions outward from named entities along declared object properties of a published ontology model. Returns an XML <ontology_traversal> document of paths and source chunk ids.",
			tool:        func() tool.InvokableTool { return agentic_rag.NewTraverseOntologyTool() },
		},
	} {
		ops = append(ops, newOntologyOperation(def))
	}
	ops = append(ops, newActionContractOperation())
	return ops
}

func newDatasetOperation(def datasetOp) Operation {
	schema := toolInputSchema(def.tool("", nil))
	setProperty(schema, "dataset_ids", map[string]any{
		"type":        "array",
		"description": "Authorized dataset ids to read from. Required: the Context API has no conversation-bound default, and every dataset must grant the caller use access.",
		"items":       map[string]any{"type": "string", "minLength": 1},
		"minItems":    1,
		"maxItems":    maxDatasetScopeSize,
	}, true)
	return Operation{
		ID:          def.id,
		Summary:     def.summary,
		Description: def.description,
		Method:      http.MethodPost,
		Path:        def.path,
		MCPName:     MCPNameFor(def.id),
		InputSchema: mustJSON(schema),
		Invoke: func(ctx context.Context, in Input) (Result, error) {
			datasetIDs, err := scopeIDs(in.Arguments, "dataset_ids", maxDatasetScopeSize)
			if err != nil {
				return Result{}, err
			}
			ctx, tenantID, err := authorizeDatasets(ctx, datasetIDs)
			if err != nil {
				return Result{}, err
			}
			if len(def.docKeys) > 0 {
				docIDs, err := documentIDs(in.Arguments, def.docKeys...)
				if err != nil {
					return Result{}, err
				}
				if err := authorizeDocuments(ctx, datasetIDs, docIDs); err != nil {
					return Result{}, err
				}
			}
			t := def.tool(tenantID, datasetIDs)
			return invokeTool(ctx, t, withoutKeys(in.Arguments, "dataset_ids"))
		},
	}
}

func newOntologyOperation(def ontologyOp) Operation {
	schema := toolInputSchema(def.tool())
	addOntologyScopeSchema(schema)
	return Operation{
		ID:          def.id,
		Summary:     def.summary,
		Description: def.description,
		Method:      http.MethodPost,
		Path:        def.path,
		MCPName:     MCPNameFor(def.id),
		InputSchema: mustJSON(schema),
		Invoke: func(ctx context.Context, in Input) (Result, error) {
			ctx, _, err := applyOntologyBinding(ctx, in)
			if err != nil {
				return Result{}, err
			}
			t := def.tool()
			return invokeTool(ctx, t, withoutKeys(in.Arguments, "model_id", "model_version", "knowledge_dataset_ids"))
		},
	}
}

func newActionContractOperation() Operation {
	schema := toolInputSchema(agentic_rag.NewActionContractTool())
	addOntologyScopeSchema(schema)
	return Operation{
		ID:          "knowledge.actions.contract",
		Summary:     "Read one ontology action's contract and verdict.",
		Description: "Read the contract, binding state and verdict of one action declared by a published ontology model. Returns an XML <action_contract> document. Read-only: the action is never invoked here.",
		Method:      http.MethodPost,
		Path:        knowledgePathPrefix + "/actions/:action/contract",
		MCPName:     MCPNameFor("knowledge.actions.contract"),
		InputSchema: mustJSON(schema),
		Invoke: func(ctx context.Context, in Input) (Result, error) {
			action, ok := in.Arguments["action"].(string)
			if !ok || strings.TrimSpace(action) == "" {
				return Result{}, badRequest("action is required")
			}
			ctx, _, err := applyOntologyBinding(ctx, in)
			if err != nil {
				return Result{}, err
			}
			t := agentic_rag.NewActionContractTool()
			return invokeTool(ctx, t, withoutKeys(in.Arguments, "model_id", "model_version", "knowledge_dataset_ids"))
		},
	}
}

// applyOntologyBinding validates the ontology scope arguments and installs the
// run's knowledge-layer binding on ctx.
func applyOntologyBinding(ctx context.Context, in Input) (context.Context, string, error) {
	modelID, ok := in.Arguments["model_id"].(string)
	if !ok || strings.TrimSpace(modelID) == "" {
		return ctx, "", badRequest("model_id is required")
	}
	version, err := optionalInt(in.Arguments, "model_version")
	if err != nil {
		return ctx, "", err
	}
	datasetIDs, err := scopeIDs(in.Arguments, "knowledge_dataset_ids", 0)
	if err != nil {
		return ctx, "", err
	}
	ctx, tenantID, err := authorizeDatasets(ctx, datasetIDs)
	if err != nil {
		return ctx, "", err
	}
	binding := agentic_rag.OntologyBinding{
		UserID:   in.UserID,
		TenantID: tenantID,
		Config: agentic_rag.OntologyRunConfig{
			ModelID:             strings.TrimSpace(modelID),
			ModelVersion:        version,
			KnowledgeDatasetIDs: datasetIDs,
		},
		Direct: true,
	}
	return agentic_rag.WithOntologyBinding(ctx, binding), tenantID, nil
}

func addOntologyScopeSchema(schema map[string]any) {
	setProperty(schema, "model_id", map[string]any{
		"type":        "string",
		"description": "Published ontology model id to read under.",
	}, true)
	setProperty(schema, "model_version", map[string]any{
		"type":        "integer",
		"description": "Published model version; omit or 0 for the latest published version.",
	}, false)
	setProperty(schema, "knowledge_dataset_ids", map[string]any{
		"type":        "array",
		"description": "Authorized dataset ids holding the model's compiled knowledge rows. Every dataset must grant the caller use access.",
		"items":       map[string]any{"type": "string", "minLength": 1},
		"minItems":    1,
	}, true)
}

func optionalInt(args map[string]any, key string) (int, error) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return 0, nil
	}
	switch value := raw.(type) {
	case int:
		return value, nil
	case int32:
		return int(value), nil
	case int64:
		return int(value), nil
	case float32:
		if float32(int(value)) != value {
			return 0, badRequest(fmt.Sprintf("%s must be an integer", key))
		}
		return int(value), nil
	case float64:
		if float64(int(value)) != value {
			return 0, badRequest(fmt.Sprintf("%s must be an integer", key))
		}
		return int(value), nil
	case json.Number:
		n, err := strconv.Atoi(value.String())
		if err != nil {
			return 0, badRequest(fmt.Sprintf("%s must be an integer", key))
		}
		return n, nil
	default:
		return 0, badRequest(fmt.Sprintf("%s must be an integer", key))
	}
}

// toolInputSchema projects an agentic tool's Info parameter contract into a
// mutable JSON-schema object map.
func toolInputSchema(t tool.BaseTool) map[string]any {
	info, err := t.Info(context.Background())
	if err != nil {
		panic(fmt.Sprintf("contextapi: tool info: %v", err))
	}
	schema := map[string]any{}
	if info.ParamsOneOf != nil {
		js, err := info.ParamsOneOf.ToJSONSchema()
		if err != nil {
			panic(fmt.Sprintf("contextapi: tool schema %s: %v", info.Name, err))
		}
		raw, err := json.Marshal(js)
		if err != nil {
			panic(fmt.Sprintf("contextapi: marshal schema %s: %v", info.Name, err))
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			panic(fmt.Sprintf("contextapi: decode schema %s: %v", info.Name, err))
		}
	}
	schema["type"] = "object"
	if _, ok := schema["properties"].(map[string]any); !ok {
		schema["properties"] = map[string]any{}
	}
	return schema
}

func setProperty(schema map[string]any, name string, definition map[string]any, required bool) {
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		props = map[string]any{}
		schema["properties"] = props
	}
	props[name] = definition
	if !required {
		return
	}
	requiredList, _ := schema["required"].([]any)
	for _, item := range requiredList {
		if str, ok := item.(string); ok && str == name {
			return
		}
	}
	schema["required"] = append(requiredList, name)
}

func mustJSON(value any) json.RawMessage {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(fmt.Sprintf("contextapi: encode schema: %v", err))
	}
	return raw
}
