import { ExpandableSearchInput } from '@/components/expandable-search-input';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { KnowledgeGraphView } from '@/components/structure-graph/knowledge-graph-view';
import {
  type ClickableNode,
  RepresentationRenderer,
} from '@/components/structure-graph/representation-renderer';
import { SkeletonCard } from '@/components/skeleton-card';
import { cn } from '@/lib/utils';
import { useTranslation } from 'react-i18next';
import { type useGraphEntitySearch } from './hooks/use-graph-entity-search';

type RepresentationContentProps = {
  graphSearch: ReturnType<typeof useGraphEntitySearch>;
  onNodeClick: (node: ClickableNode) => void;
};

export function RepresentationContent({
  graphSearch,
  onNodeClick,
}: RepresentationContentProps) {
  const { t } = useTranslation();
  const {
    data,
    loading,
    templates,
    selectedTemplate,
    isGraphKind,
    entityOptions,
    searchKeyword,
    graphSelectValue,
    highlightNodeId,
    handleSelectEntity,
    handleNoMatchEnter,
    handleSearchKeywordChange,
  } = graphSearch;

  const showGraphView =
    isGraphKind && !(loading && !data) && templates.length > 0;

  return (
    <section
      className={cn(
        'rounded-2xl h-full flex flex-col',
        !showGraphView && 'p-5',
      )}
    >
      {showGraphView ? (
        <KnowledgeGraphView
          template={selectedTemplate}
          entityOptions={entityOptions}
          searchValue={graphSelectValue}
          highlightNodeId={highlightNodeId}
          totalEntities={data?.total_entities}
          returnedEntities={data?.returned_entities}
          onSelectEntity={handleSelectEntity}
          onSearch={handleNoMatchEnter}
          onNodeClick={onNodeClick}
        />
      ) : (
        <>
          <div className="flex items-center gap-2">
            <div className="min-w-0">
              {isGraphKind ? (
                <SelectWithSearch
                  options={entityOptions}
                  value={graphSelectValue}
                  onChange={handleSelectEntity}
                  placeholder={t('knowledgeCompilation.searchEntity')}
                  allowClear
                  onNoMatchEnter={handleNoMatchEnter}
                  disableAutoSelectOnEnter
                />
              ) : (
                <ExpandableSearchInput
                  value={searchKeyword}
                  onChange={handleSearchKeywordChange}
                  placeholder={t('common.search')}
                />
              )}
            </div>
          </div>
          {loading && !data && <SkeletonCard className="mt-6" />}
          {!(loading && !data) && templates.length === 0 && (
            <div className="mt-6 text-text-secondary">
              {t('knowledgeCompilation.representationEmpty')}
            </div>
          )}
          {!(loading && !data) && templates.length > 0 && (
            <RepresentationRenderer
              template={selectedTemplate}
              onNodeClick={onNodeClick}
              highlightNodeId={highlightNodeId}
              totalEntities={data?.total_entities}
              returnedEntities={data?.returned_entities}
            />
          )}
        </>
      )}
    </section>
  );
}
