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

import { EmptyType } from '@/components/empty/constant';
import Empty from '@/components/empty/empty';
import { FilterButton } from '@/components/list-filter-bar';
import { FilterPopover } from '@/components/list-filter-bar/filter-popover';
import { FilterCollection } from '@/components/list-filter-bar/interface';
import { Card } from '@/components/ui/card';
import { ChunkImages } from '@/components/chunk-images';
import { useTranslate } from '@/hooks/common-hooks';
import { useTestRetrieval } from '@/hooks/use-knowledge-request';
import { ITestingChunk } from '@/interfaces/database/dataset';
import { sanitizeChunkText } from '@/utils/dom-util';
import { t } from 'i18next';
import classNames from 'classnames';
import camelCase from 'lodash/camelCase';
import { useMemo } from 'react';

const similarityList: Array<{ field: keyof ITestingChunk; label: string }> = [
  { field: 'similarity', label: 'Hybrid Similarity' },
  { field: 'term_similarity', label: 'Term Similarity' },
  { field: 'vector_similarity', label: 'Vector Similarity' },
];

const ChunkTitle = ({ item }: { item: ITestingChunk }) => {
  const { t } = useTranslate('knowledgeDetails');
  return (
    <div className="text-xs text-text-secondary italic space-x-4 rtl:space-x-reverse">
      {similarityList.map((x) => (
        <p key={x.field} className="inline">
          {((item[x.field] as number) * 100).toFixed(2)}{' '}
          <dfn>{t(camelCase(x.field))}</dfn>
        </p>
      ))}
    </div>
  );
};

type TestingResultProps = Pick<
  ReturnType<typeof useTestRetrieval>,
  'data' | 'filterValue' | 'handleFilterSubmit' | 'loading'
>;

export function TestingResult({
  filterValue,
  handleFilterSubmit,
  loading,
  data,
}: TestingResultProps) {
  const filters: FilterCollection[] = useMemo(() => {
    return [
      {
        field: 'doc_ids',
        label: 'File',
        list:
          data.doc_aggs?.map((x) => ({
            id: x.doc_id,
            label: x.doc_name,
            count: x.count,
          })) ?? [],
      },
    ];
  }, [data.doc_aggs]);

  return (
    <article className="size-full min-h-0 flex flex-col">
      <header className="shrink-0 px-5 py-3 flex justify-between items-center">
        <h2 className="font-semibold text-base leading-8">
          {t('knowledgeDetails.testResults')}
        </h2>
        <span className="mr-auto text-sm text-text-secondary pl-2">
          {t('common.total')}: {data.total}
        </span>

        <FilterPopover
          filters={filters}
          onChange={handleFilterSubmit}
          value={filterValue}
        >
          <FilterButton></FilterButton>
        </FilterPopover>
      </header>

      <>
        {data.chunks?.length > 0 && !loading && (
          <>
            <section className="px-5 pb-5 flex-1 min-h-0 flex flex-col gap-5 overflow-auto scrollbar-thin">
              {data.chunks?.map((x) => (
                <article key={x.id}>
                  <Card className="px-5 py-2.5 bg-transparent shadow-none">
                    <ChunkTitle item={x}></ChunkTitle>
                    <ChunkImages
                      content={x.content}
                      refs={x.image_refs}
                      documentId={x.document_id}
                      chunkId={x.id}
                      showExcerpt
                    >
                      <div
                        className={classNames(
                          '!mt-2.5 overflow-x-auto scrollbar-thin whitespace-pre-wrap text-base',
                          '[&_em]:text-accent-primary [&_em]:not-italic',
                          '[&_table]:w-full [&_table]:min-w-max [&_table]:border-collapse [&_table]:text-sm',
                          '[&_th]:border [&_th]:border-border-button [&_th]:bg-bg-card [&_th]:px-2 [&_th]:py-1 [&_th]:text-left',
                          '[&_td]:border [&_td]:border-border-button [&_td]:px-2 [&_td]:py-1 [&_td]:whitespace-nowrap',
                        )}
                        dangerouslySetInnerHTML={{
                          __html: sanitizeChunkText(x.highlight || x.content),
                        }}
                      />
                    </ChunkImages>
                    <div className="mt-2.5 text-right text-xs text-text-secondary">
                      {x.document_keyword}
                    </div>
                  </Card>
                </article>
              ))}
            </section>
          </>
        )}
        {!data.chunks?.length && !loading && (
          <div className="flex-1 min-h-0 p-5 flex justify-center items-center">
            <div>
              <Empty type={EmptyType.SearchData} iconWidth={80}>
                <div className="text-text-secondary text-sm">
                  {t(
                    data.isRuned
                      ? 'knowledgeDetails.noTestResultsForRuned'
                      : 'knowledgeDetails.noTestResultsForNotRuned',
                  )}
                </div>
              </Empty>
            </div>
          </div>
        )}
      </>
    </article>
  );
}

/*
 * Enterprise modifications - keep on sync from open-source ragflow.
 * - Style retrieval result tables and make wide tables horizontally scrollable;
 *   this page-specific markup cannot be replaced by an overlay.
 */
