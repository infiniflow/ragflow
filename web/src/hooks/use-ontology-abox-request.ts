/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import kbService from '@/services/knowledge-service';
import documentStructureService from '@/services/document-structure-service';
import { keepPreviousData, useQueries, useQuery } from '@tanstack/react-query';

/** A panel shows a page, not a dump. */
export const AboxPageSize = 30;

/**
 * The canvas node budget.
 *
 * Not a page size: a list can say "12–30 of 240" and still reach row 240, while
 * a canvas has to decide up front how much it draws. 60 keeps a bubble graph
 * readable; the response reports the remainder so the UI can point at the list.
 */
export const AboxNodeBudget = 60;

interface GraphArgs {
  datasetId: string;
  documentId?: string;
  templateId?: string;
  class?: string;
  hop: number;
  enabled: boolean;
}

interface RowArgs {
  datasetId: string;
  documentId?: string;
  templateId?: string;
  kind: 'entity' | 'relation';
  class?: string;
  property?: string;
  sourceType?: string;
  targetType?: string;
  offset: number;
  enabled: boolean;
}

export const OntologyAboxKeys = {
  graph: (args: Omit<GraphArgs, 'enabled'>) =>
    [
      'ontology-abox-graph',
      args.datasetId,
      args.documentId,
      args.templateId,
      args.class,
      args.hop,
    ] as const,
  rows: (args: Omit<RowArgs, 'enabled'>) =>
    [
      'ontology-abox-rows',
      args.datasetId,
      args.documentId,
      args.templateId,
      args.kind,
      args.class,
      args.property,
      args.sourceType,
      args.targetType,
      args.offset,
    ] as const,
  evidence: (datasetId?: string, documentId?: string, chunkIds?: string[]) =>
    ['ontology-evidence', datasetId, documentId, chunkIds] as const,
};

/** The bounded subgraph behind the instance canvas. */
export function useOntologyGraph({
  datasetId,
  documentId,
  templateId,
  class: entityClass,
  hop,
  enabled,
}: GraphArgs) {
  return useQuery({
    queryKey: OntologyAboxKeys.graph({
      datasetId,
      documentId,
      templateId,
      class: entityClass,
      hop,
    }),
    enabled: enabled && !!datasetId,
    placeholderData: keepPreviousData,
    queryFn: () =>
      documentStructureService.getOntologyGraph(datasetId, {
        class: entityClass || undefined,
        template_id: templateId,
        document_id: documentId,
        hop,
        limit: AboxNodeBudget,
      }),
  });
}

/** One page of rows — the only view that can reach the last one. */
export function useOntologyRows({
  datasetId,
  documentId,
  templateId,
  kind,
  class: entityClass,
  property,
  sourceType,
  targetType,
  offset,
  enabled,
}: RowArgs) {
  return useQuery({
    queryKey: OntologyAboxKeys.rows({
      datasetId,
      documentId,
      templateId,
      kind,
      class: entityClass,
      property,
      sourceType,
      targetType,
      offset,
    }),
    enabled: enabled && !!datasetId,
    placeholderData: keepPreviousData,
    queryFn: () =>
      documentStructureService.getOntologyArtifacts(datasetId, {
        kind,
        class: entityClass || undefined,
        property: property || undefined,
        source_type: sourceType || undefined,
        target_type: targetType || undefined,
        template_id: templateId,
        document_id: documentId,
        offset,
        limit: AboxPageSize,
      }),
  });
}

export interface EvidenceChunk {
  id: string;
  text: string;
}

/**
 * One request per document, because the chunk endpoint is document-scoped and a
 * dataset-scope row's chunks come from every document that mentioned the
 * instance. Asking once per document is what keeps the sheet honest about "this
 * instance was read in three documents" instead of showing one of them.
 */
export const loadEvidenceChunks = async (
  datasetId: string,
  documentId: string,
  chunkIds: string[],
): Promise<EvidenceChunk[]> => {
  const response = await kbService.chunkList({
    dataset_id: datasetId,
    document_id: documentId,
    chunk_ids: chunkIds,
    page_size: 100,
  });
  const chunks = (response?.data?.data?.chunks ?? []) as Record<
    string,
    unknown
  >[];
  return chunks.map((chunk) => ({
    id: String(chunk.chunk_id ?? chunk.id ?? ''),
    text: String(chunk.content_with_weight ?? ''),
  }));
};

/**
 * The source chunks behind one assertion or instance.
 *
 * Reads one document at a time because the chunk endpoint is document-scoped;
 * a closed view reads nothing.
 */
export function useOntologyEvidenceChunks({
  open = true,
  datasetId,
  documentIds,
  chunkIds,
}: {
  open?: boolean;
  datasetId?: string;
  documentIds?: string[];
  chunkIds?: string[];
}): { chunks: EvidenceChunk[]; loading: boolean } {
  const documents = documentIds ?? [];
  const ids = chunkIds ?? [];
  const queries = useQueries({
    queries: documents.map((documentId) => ({
      queryKey: OntologyAboxKeys.evidence(datasetId, documentId, ids),
      enabled: open && !!datasetId && ids.length > 0,
      queryFn: () => loadEvidenceChunks(datasetId as string, documentId, ids),
    })),
  });

  const chunks = queries.flatMap((query) => query.data ?? []);
  const loading = queries.some((query) => query.isLoading);
  return { chunks, loading };
}
