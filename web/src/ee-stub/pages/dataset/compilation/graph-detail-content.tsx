import { type SelectWithSearchFlagOptionType } from '@/components/originui/select-with-search';
import { KnowledgeGraphView } from '@/components/structure-graph/knowledge-graph-view';
import type { IStructureGraphTemplate } from '@/interfaces/database/document-structure';

type GraphDetailContentProps = {
  template?: IStructureGraphTemplate;
  entityOptions: SelectWithSearchFlagOptionType[];
  searchValue: string;
  highlightNodeId: string | null;
  totalEntities?: number;
  returnedEntities?: number;
  onSelectEntity: (name: string) => void;
  onSearch: (keywords: string) => void;
};

// Community edition: graph artifacts are read-only, so this renders the plain
// knowledge graph view without the editing drawer or commit flow.
export function GraphDetailContent({
  template,
  entityOptions,
  searchValue,
  highlightNodeId,
  totalEntities,
  returnedEntities,
  onSelectEntity,
  onSearch,
}: GraphDetailContentProps) {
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
    />
  );
}
