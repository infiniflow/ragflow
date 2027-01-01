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

import ArtifactForceGraph from '@/components/artifact-force-graph';
import { OntologyAboxPanel } from '@/components/ontology-abox';
import { TreeView, type TreeDataItem } from '@/components/ui/tree-view';
import { CompilationTemplateKind } from '@/constants/compilation';
import { renderRepresentation } from '@/ee/components/structure-graph/representation-renderer';
import { graphEditEnabled } from '@/ee/constants/feature-flags';
import {
  type IArtifactGraph,
  type IArtifactGraphEntity,
} from '@/interfaces/database/dataset';
import {
  type IClaimEvidence,
  type IStructureGraphTemplate,
  type StructureTemplateKind,
} from '@/interfaces/database/document-structure';
import { useCallback, useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import {
  adaptKnowledgeGraphToForceGraph,
  adaptPageIndexToTreeData,
  adaptTreeToTreeData,
} from './adapters';
import MindMapG6Graph from './mindmap-g6-graph';
import {
  getKnowledgeGraphNodeLabel,
  useKnowledgeGraphNodeColor,
} from './use-knowledge-graph-node-style';

export interface ClickableNode {
  id: string;
  name?: string;
  source_chunk_ids?: string[];
  /** Tree leaves only: whether this node has child clusters. */
  hasChildren?: boolean;
  /** Leaf claim badge (tree slot). 0/undefined ⇒ nothing for the claims panel. */
  badge?: React.ReactNode;
  /** page_index fact/conclusion: gate-verified quotes for the detail panel. */
  description?: string;
  evidence?: IClaimEvidence[];
}

export interface ClickableEdge {
  from: string;
  to: string;
  type?: string;
  source_chunk_ids?: string[];
}

const EmptyForceGraphData: IArtifactGraph = { entities: [], relations: [] };

export interface RepresentationRendererProps {
  template?: IStructureGraphTemplate;
  onNodeClick?: (node: ClickableNode) => void;
  onEdgeClick?: (edge: ClickableEdge) => void;
  highlightNodeId?: string | null;
  totalEntities?: number;
  returnedEntities?: number;
  /**
   * Scope for the ontology model graph's drill-down (only that representation
   * queries the index directly). Without it the graph still renders, but its
   * class and property panels do not offer the drill-down.
   */
  datasetId?: string;
  /**
   * The document the page is showing, when it is a document page. Passed through
   * so the ontology drill-down counts and lists the SAME scope the graph's
   * numbers came from.
   */
  documentId?: string;
  templateId?: string;
}

function UnsupportedPlaceholder({ kind }: { kind: StructureTemplateKind }) {
  const { t } = useTranslation();

  return (
    <div className="flex items-center justify-center h-full text-text-secondary">
      {t('knowledgeCompilation.representationUnsupported', {
        kind,
        defaultValue: 'This representation type is not supported yet.',
      })}
    </div>
  );
}

/**
 * Renders a structure template and forwards supported node selections.
 * Knowledge graphs receive entity-type colors and labels; other graph views
 * retain the shared defaults.
 */
export function RepresentationRenderer({
  template,
  onNodeClick,
  onEdgeClick,
  highlightNodeId,
  totalEntities,
  returnedEntities,
  datasetId,
  documentId,
  templateId,
}: RepresentationRendererProps) {
  const getKnowledgeGraphNodeColor = useKnowledgeGraphNodeColor();
  const handleTreeItemClick = useCallback(
    (item: TreeDataItem | undefined) => {
      if (item?.source_chunk_ids?.length) {
        onNodeClick?.({
          id: item.id,
          name: item.name,
          source_chunk_ids: item.source_chunk_ids,
          // Tree leaves are where the claims UI attaches; branches are pure
          // structure and clicking them keeps the old behaviour.
          hasChildren: !!item.children?.length,
          badge: item.badge,
          description: item.description,
          evidence: item.evidence,
        });
      }
    },
    [onNodeClick],
  );

  // In the enterprise graph editor, entities without source chunks still emit
  // a click so downstream clears the chunk filter (or opens the editor). The
  // community view keeps the original inert behavior.
  const handleArtifactNodeClick = useCallback(
    (node: IArtifactGraphEntity) => {
      if (!graphEditEnabled && !node.source_chunk_ids?.length) {
        return;
      }
      onNodeClick?.({
        id: node.slug,
        name: node.name,
        source_chunk_ids: node.source_chunk_ids ?? [],
        description: node.description,
      });
    },
    [onNodeClick],
  );

  const handleArtifactEdgeClick = useCallback(
    (link: {
      source: string;
      target: string;
      type?: string;
      source_chunk_ids?: string[];
    }) => {
      onEdgeClick?.({
        from: link.source,
        to: link.target,
        type: link.type,
        source_chunk_ids: link.source_chunk_ids,
      });
    },
    [onEdgeClick],
  );

  const handleMindMapNodeClick = useCallback(
    (node: ClickableNode) => {
      if (node.source_chunk_ids?.length) {
        onNodeClick?.(node);
      }
    },
    [onNodeClick],
  );

  const getArtifactNodeName = useCallback(
    (node: IArtifactGraphEntity) => node.name,
    [],
  );

  const treeData = useMemo<TreeDataItem[]>(() => {
    if (!template) return [];
    if (template.kind === CompilationTemplateKind.PageIndex) {
      return adaptPageIndexToTreeData(template);
    }
    if (template.kind === CompilationTemplateKind.Tree) {
      return adaptTreeToTreeData(template);
    }
    return [];
  }, [template]);

  // Keep a stable reference across re-renders so the memoized ArtifactForceGraph
  // does not restart its force simulation when only highlightNodeId changes
  const forceGraphData = useMemo<IArtifactGraph>(
    () =>
      template
        ? adaptKnowledgeGraphToForceGraph(template)
        : EmptyForceGraphData,
    [template],
  );

  if (!template) {
    return null;
  }

  switch (template.kind) {
    case CompilationTemplateKind.PageIndex:
      return (
        <div className="mt-6 overflow-auto scrollbar-auto">
          <TreeView
            data={treeData}
            expandAll
            onSelectChange={handleTreeItemClick}
          />
        </div>
      );
    case CompilationTemplateKind.Tree:
      return (
        <div className="mt-6 overflow-auto scrollbar-auto">
          <TreeView
            data={treeData}
            expandAll
            onSelectChange={handleTreeItemClick}
          />
        </div>
      );
    case CompilationTemplateKind.KnowledgeGraph:
      return (
        <div className="mt-6 flex-1 min-h-0">
          <ArtifactForceGraph
            data={forceGraphData}
            show
            getNodeId={getArtifactNodeName}
            getNodeColor={getKnowledgeGraphNodeColor}
            getNodeLabel={getKnowledgeGraphNodeLabel}
            onNodeClick={handleArtifactNodeClick}
            onLinkClick={graphEditEnabled ? handleArtifactEdgeClick : undefined}
            highlightNodeId={highlightNodeId}
            totalEntities={totalEntities}
            returnedEntities={returnedEntities}
          />
        </div>
      );
    case CompilationTemplateKind.Ontology:
      // The ABox of this scope: the instances and assertions the model
      // actually produced, as pages of rows with the source text behind each
      // one. It is a list rather than a graph on purpose — the graph answered
      // "what does the model declare", which is the template editor's job, and
      // it left the rows of a class reachable only through a drill-down that
      // could not say how much of them was on screen.
      return (
        <div className="mt-6 flex-1 min-h-0">
          <OntologyAboxPanel
            datasetId={datasetId ?? ''}
            documentId={documentId}
            templateId={templateId ?? template?.template_id}
            classes={template.ontology?.classes}
            properties={template.ontology?.properties}
          />
        </div>
      );
    case CompilationTemplateKind.MindMap:
      return (
        <div className="mt-6 flex-1 min-h-0">
          <MindMapG6Graph
            template={template}
            show
            onNodeClick={handleMindMapNodeClick}
          />
        </div>
      );
    case CompilationTemplateKind.MemoryFacts:
      return (
        <div className="mt-6 flex-1 min-h-0">
          <ArtifactForceGraph
            data={forceGraphData}
            show
            getNodeId={getArtifactNodeName}
            onNodeClick={handleArtifactNodeClick}
            totalEntities={totalEntities}
            returnedEntities={returnedEntities}
          />
        </div>
      );
    case CompilationTemplateKind.MemoryNotes:
      return (
        <div className="mt-6 flex-1 min-h-0">
          <MindMapG6Graph
            template={template}
            show
            onNodeClick={handleMindMapNodeClick}
          />
        </div>
      );
    case CompilationTemplateKind.Empty:
      return (
        <div className="mt-6 flex-1 min-h-0">
          <ArtifactForceGraph
            data={forceGraphData}
            show
            getNodeId={getArtifactNodeName}
            onNodeClick={handleArtifactNodeClick}
            totalEntities={totalEntities}
            returnedEntities={returnedEntities}
          />
        </div>
      );
    default:
      return (
        renderRepresentation({ template, onNodeClick }) ?? (
          <UnsupportedPlaceholder kind={template.kind} />
        )
      );
  }
}
