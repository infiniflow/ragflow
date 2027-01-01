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

import {
  type ClickableEdge,
  type ClickableNode,
} from '@/components/structure-graph/representation-renderer';
import { RepresentationContent } from './representation-content';
import { CompilationTemplateKind } from '@/constants/compilation';
import { useFetchDocumentClaims } from '@/hooks/use-document-request';
import { memo, useCallback, useEffect, useState } from 'react';
import type {
  ClaimsPanelState,
  EvidencePanelState,
} from './components/claim-list';
import { useGraphEntitySearch } from './hooks/use-graph-entity-search';
import { useGetKnowledgeSearchParams } from '@/hooks/route-hook';

export type {
  ClaimsPanelState,
  EvidencePanelState,
} from './components/claim-list';

interface RepresentationProps {
  // The template select lives in the page's tab row, so the graph/entity
  // search state is owned by the view switch above and passed down as one bag.
  graphSearch: ReturnType<typeof useGraphEntitySearch>;
  // The claims / evidence panels belong to the artifact page's middle column,
  // not inside this tree view. The selection still lives here (it is driven by
  // node clicks), but the resolved content is published upward and the page
  // decides where to render it.
  onClaimsPanelChange?: (panel: ClaimsPanelState | null) => void;
  onEvidencePanelChange?: (panel: EvidencePanelState | null) => void;
  onEdgeClick?: (edge: ClickableEdge) => void;
  canEditDocument?: boolean;
  datasetId?: string;
  documentId?: string;
}

function Representation({
  graphSearch,
  onClaimsPanelChange,
  onEvidencePanelChange,
  onEdgeClick,
  canEditDocument,
  datasetId,
  documentId,
}: RepresentationProps) {
  // Both halves of the scope: the panel shows ONE document, so the ontology ABox
  // has to be narrowed the same way. Without the document id the panel would
  // list rows from other documents under this document's heading.
  const { knowledgeId, documentId: routeDocumentId } =
    useGetKnowledgeSearchParams();
  datasetId = datasetId ?? knowledgeId;
  documentId = documentId ?? routeDocumentId;

  const [claimsLeaf, setClaimsLeaf] = useState<ClickableNode | null>(null);
  const [evidenceDetail, setEvidenceDetail] = useState<ClickableNode | null>(
    null,
  );

  const { selectedTemplateId, selectedTemplate, handleNodeClick } = graphSearch;

  // Tree leaves carry a claim-count badge: clicking one opens its claims in the
  // artifact page's middle column, in addition to the usual chunk navigation.
  // Branch clicks close the panel — they are pure structure and their
  // descendants own the claims. The panels themselves are rendered by the page
  // (as a resizable column), so only the resolved content is published upward.
  const { data: claimsData, loading: claimsLoading } = useFetchDocumentClaims(
    claimsLeaf?.source_chunk_ids,
    selectedTemplateId,
  );

  const handleCloseClaims = useCallback(() => setClaimsLeaf(null), []);
  const handleCloseEvidence = useCallback(() => setEvidenceDetail(null), []);

  // The claims / evidence panels only make sense for compilation templates
  // that actually produce claim rows. Right now that's page_index (titles
  // + claim/fact/conclusion entities with gate-verified evidence) and tree
  // (RAPTOR leaf clusters with harvested claims). Other templates
  // (knowledge_graph, mind_map, timeline, wiki, memory_facts,
  // memory_notes, empty) emit no claim rows at all, so opening the
  // panel for them would only ever show the empty state.
  const supportsClaims =
    selectedTemplate?.kind === CompilationTemplateKind.PageIndex ||
    selectedTemplate?.kind === CompilationTemplateKind.Tree;

  // Wait for the fetch to settle before committing to either panel. While it
  // is in flight, publish the claims panel in its loading state so the middle
  // column is stable and honest — publishing the node-detail panel during the
  // load made it flash first and then be overwritten by the claims panel (or,
  // for a node without claims, it just stayed there looking unexplained). The
  // page stacks both panels in one slot, so the choice is exclusive — and it
  // can only be made once the claim count is known.
  const claimsSettled = Boolean(claimsLeaf) && !claimsLoading;
  const hasClaims = claimsSettled && (claimsData?.claims?.length ?? 0) > 0;

  useEffect(() => {
    if (!supportsClaims) {
      onClaimsPanelChange?.(null);
      return;
    }
    if (claimsLeaf && !claimsSettled) {
      onClaimsPanelChange?.({
        clusterName: claimsLeaf.name,
        claims: [],
        total: 0,
        loading: true,
        onClose: handleCloseClaims,
      });
      return () => onClaimsPanelChange?.(null);
    }
    // No claims and no node detail: keep the claims panel open with its empty
    // state when the click actually addressed chunks (a real leaf), so the
    // column answers "why nothing" instead of silently closing. Branch nodes
    // without source_chunk_ids close it -- they are pure structure.
    const showEmptyClaims =
      claimsSettled &&
      !hasClaims &&
      !evidenceDetail &&
      Boolean(claimsLeaf?.source_chunk_ids?.length);
    onClaimsPanelChange?.(
      claimsLeaf && (hasClaims || showEmptyClaims)
        ? {
            clusterName: claimsLeaf.name,
            claims: claimsData?.claims ?? [],
            total: claimsData?.total ?? 0,
            loading: claimsLoading,
            onClose: handleCloseClaims,
          }
        : null,
    );
    // Clear on unmount too: switching the left view back to the document
    // preview unmounts the tree, and the page must drop the column with it.
    return () => onClaimsPanelChange?.(null);
  }, [
    claimsLeaf,
    claimsData,
    claimsLoading,
    claimsSettled,
    evidenceDetail,
    hasClaims,
    handleCloseClaims,
    onClaimsPanelChange,
    supportsClaims,
  ]);

  useEffect(() => {
    if (!supportsClaims) {
      onEvidencePanelChange?.(null);
      return;
    }
    onEvidencePanelChange?.(
      claimsSettled && !hasClaims && evidenceDetail
        ? {
            nodeName: evidenceDetail.name,
            description: evidenceDetail.description,
            evidence: evidenceDetail.evidence ?? [],
            onClose: handleCloseEvidence,
          }
        : null,
    );
    return () => onEvidencePanelChange?.(null);
  }, [
    claimsSettled,
    evidenceDetail,
    handleCloseEvidence,
    hasClaims,
    onEvidencePanelChange,
    supportsClaims,
  ]);

  const handleNodeClickWithClaims = useCallback(
    (node: ClickableNode) => {
      // Skip the claims / evidence panel state for templates that have no
      // claim rows: setting the leaf would fire a guaranteed-empty fetch.
      // Chunk-list filtering still runs through ``handleNodeClick`` below.
      if (supportsClaims) {
        // Any node can own claims — a page_index heading covers the chunks of its
        // whole section, so the claims belonging to it are the ones sourced from
        // those chunks. Nothing here keys off ``badge``: the structure compiler
        // never writes ``claim_count``, so gating on it kept the panel shut for
        // every node. Whether the panel actually opens is decided by the fetch
        // below, once we know the node has claims.
        setClaimsLeaf(node);
        // The node-detail panel is ONLY for nodes carrying gate-verified quotes
        // (page_index fact/conclusion rows). A description alone would make
        // every tree node fall back to it when no claims exist -- an
        // unexplained block of compiled summary text in the claims slot.
        setEvidenceDetail(node.evidence?.length ? node : null);
      }
      handleNodeClick(node);
    },
    [handleNodeClick, supportsClaims],
  );

  return (
    <RepresentationContent
      graphSearch={graphSearch}
      onNodeClick={handleNodeClickWithClaims}
      onEdgeClick={onEdgeClick}
      canEditDocument={canEditDocument}
      datasetId={datasetId}
      documentId={documentId}
    />
  );
}

export default memo(Representation);

export type { ClickableEdge, ClickableNode };
