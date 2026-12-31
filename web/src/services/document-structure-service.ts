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

import api from '@/utils/api';
import request from '@/utils/next-request';

export const getDocumentStructureGraph = (
  datasetId: string,
  documentId: string,
  keywords?: string,
) =>
  request.get(api.documentStructureGraph(datasetId, documentId), {
    params: keywords ? { keywords } : undefined,
  });

export const getDocumentStructureClaims = (
  datasetId: string,
  documentId: string,
  params: {
    chunk_ids?: string;
    template_id?: string;
    offset?: number;
    limit?: number;
  } = {},
) =>
  request.get(api.documentStructureClaims(datasetId, documentId), {
    params,
  });

export const deleteDocumentStructureGraph = (
  datasetId: string,
  documentId: string,
  templateId: string,
  expectedVersion?: number,
) =>
  request.delete(api.documentStructureGraph(datasetId, documentId), {
    data: { template_id: templateId, expected_version: expectedVersion },
  });

/**
 * One page of a scope's compiled rows — the ABox browser's single read.
 *
 * `kind` decides whether the page answers instances (`entity`) or assertions
 * (`relation`); `class` / `property` narrow it and are OMITTED for "everything"
 * (an empty term list means opposite things on the two engines, so the absent
 * key is the only spelling that means "all").
 */
export const getOntologyArtifacts = (
  datasetId: string,
  params: {
    kind: 'entity' | 'relation';
    class?: string;
    property?: string;
    source_type?: string;
    target_type?: string;
    template_id?: string;
    document_id?: string;
    offset?: number;
    limit?: number;
  },
) =>
  request.get(api.ontologyArtifacts(datasetId), {
    params,
  });

// The ABox canvas read. `class` picks the centre of the walk, `hop` how far it
// widens into neighbouring classes, `limit` how many nodes it may draw.
export const getOntologyGraph = (
  datasetId: string,
  params: {
    class?: string;
    template_id?: string;
    document_id?: string;
    hop?: number;
    limit?: number;
  },
) =>
  request.get(api.ontologyGraph(datasetId), {
    params,
  });

const documentStructureService = {
  getDocumentStructureGraph,
  getDocumentStructureClaims,
  deleteDocumentStructureGraph,
  getOntologyArtifacts,
  getOntologyGraph,
};

export default documentStructureService;
