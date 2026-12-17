import { type SelectWithSearchFlagOptionType } from '@/components/originui/select-with-search';
import { KnowledgeGraphView } from '@/components/structure-graph/knowledge-graph-view';
import type {
  ClickableEdge,
  ClickableNode,
} from '@/components/structure-graph/representation-renderer';
import type { IStructureGraphTemplate } from '@/interfaces/database/document-structure';

type GraphEditKnowledgeViewProps = {
  template?: IStructureGraphTemplate;
  entityOptions: SelectWithSearchFlagOptionType[];
  searchValue: string;
  highlightNodeId: string | null;
  totalEntities?: number;
  returnedEntities?: number;
  onSelectEntity: (name: string) => void;
  onSearch: (keywords: string) => void;
  onNodeClick?: (node: ClickableNode) => void;
  /** Relation click callback used to filter related chunks. */
  onEdgeClick?: (edge: ClickableEdge) => void;
  canEditDocument?: boolean;
  datasetId?: string;
  documentId?: string;
};

// Community edition: graph artifacts are read-only, so the per-file graph view
// renders the plain knowledge graph without the edit mode.
export function GraphEditKnowledgeView({
  template,
  entityOptions,
  searchValue,
  highlightNodeId,
  totalEntities,
  returnedEntities,
  onSelectEntity,
  onSearch,
  onNodeClick,
  onEdgeClick,
}: GraphEditKnowledgeViewProps) {
  return (
    <KnowledgeGraphView
      template={template}
      entityOptions={entityOptions}
      searchValue={searchValue}
      highlightNodeId={highlightNodeId}
      totalEntities={totalEntities}
      returnedEntities={returnedEntities}
      onSelectEntity={onSelectEntity}
      onSearch={onSearch}
      onNodeClick={onNodeClick}
      onEdgeClick={onEdgeClick}
    />
  );
}
