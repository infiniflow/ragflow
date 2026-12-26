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

import { useFetchDocumentsByIds } from '@/hooks/use-document-request';
import {
  useFetchArtifactPage,
  useUpdateArtifactPage,
} from '@/hooks/use-knowledge-request';
import type { Docagg } from '@/interfaces/database/chat';
import type { IArtifact } from '@/interfaces/database/dataset';
import { collectWikiOutlinks } from '@/lib/editor/wiki-outlinks';
import { downloadMarkdownFile } from '@/utils/file-util';
import type { WikiPageType } from '@/utils/wiki-link-util';
import { useArtifactPermissions } from '@/ee/pages/dataset/compilation/use-artifact-permissions';
import { Download, MoveLeft } from 'lucide-react';
import { useCallback, useEffect, useMemo } from 'react';
import { useTranslation } from 'react-i18next';

import MarkdownEditor from '@/components/markdown-editor';
import { ReferenceDocumentList } from '@/components/next-message-item/reference-document-list';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip';

import { useWikiEditor } from './hooks/use-wiki-editor';
import { useWikiLinkNavigation } from './hooks/use-wiki-link-navigation';

type WikiDetailContentBasicProps = {
  selectedArtifact: IArtifact;
  onSelectArtifact: (artifact: IArtifact) => void;
};

function WikiPageSkeleton() {
  return (
    <div className="py-6" aria-hidden="true">
      <div className="space-y-3">
        <Skeleton className="h-4 w-full" />
        <Skeleton className="h-4 w-11/12" />
        <Skeleton className="h-4 w-4/5" />
        <Skeleton className="h-4 w-3/5" />
      </div>
      <Skeleton className="mt-8 h-7 w-2/5" />
      <div className="mt-5 space-y-3">
        <Skeleton className="h-4 w-full" />
        <Skeleton className="h-4 w-10/12" />
        <Skeleton className="h-4 w-full" />
        <Skeleton className="h-4 w-2/3" />
      </div>
    </div>
  );
}

/**
 * Community wiki page: the page can be edited and saved, but the edition keeps
 * no per-page version history. The enterprise entry at
 * `@/ee/pages/dataset/compilation/wiki-detail-content` wraps this same page
 * shape with its history UI.
 */
export function WikiDetailContentBasic({
  selectedArtifact,
  onSelectArtifact,
}: WikiDetailContentBasicProps) {
  const { t } = useTranslation();
  const { data: pageData, loading } = useFetchArtifactPage(selectedArtifact);
  const { updateArtifactPage, loading: saving } = useUpdateArtifactPage();
  const isPageLoading =
    loading &&
    (!pageData ||
      pageData.slug !== selectedArtifact.slug ||
      pageData.page_type !== selectedArtifact.page_type);

  const {
    currentEntry,
    previousEntry,
    canGoBack,
    push,
    goBack,
    reset,
    updateCurrentTitle,
  } = useWikiLinkNavigation();

  useEffect(() => {
    if (!currentEntry || !pageData) return;
    if (currentEntry.slug !== pageData.slug) return;
    updateCurrentTitle(pageData.title);
    // oxlint-disable-next-line react/exhaustive-deps
  }, [currentEntry?.slug, pageData?.slug, pageData?.title, updateCurrentTitle]);

  useEffect(() => {
    if (currentEntry?.slug === selectedArtifact.slug) return;

    reset({
      slug: selectedArtifact.slug,
      title: selectedArtifact.title,
      pageType: selectedArtifact.page_type ?? '',
    });
    // oxlint-disable-next-line react/exhaustive-deps
  }, [
    selectedArtifact.slug,
    selectedArtifact.title,
    selectedArtifact.page_type,
    currentEntry?.slug,
    reset,
  ]);

  const content = pageData?.content_md_rendered ?? '';
  const title =
    currentEntry?.title ||
    pageData?.title ||
    selectedArtifact.title ||
    currentEntry?.slug ||
    '';

  const {
    editedContent,
    isDirty,
    handleContentChange,
    handleCancelEdit,
    handleMarkAsSaved,
  } = useWikiEditor({
    content,
    artifactSlug: selectedArtifact.slug,
  });

  const { canEdit } = useArtifactPermissions(pageData, false);

  const { documents } = useFetchDocumentsByIds(pageData?.source_doc_ids ?? []);

  const referenceDocuments = useMemo<Docagg[]>(() => {
    return documents.map((doc): Docagg => ({
      doc_id: doc.id,
      doc_name: doc.name,
      count: 0,
    }));
  }, [documents]);

  const handleSave = useCallback(async () => {
    if (!pageData) return;

    const result = await updateArtifactPage({
      pageType: pageData.page_type,
      slug: pageData.slug,
      body: {
        content_md: editedContent,
        comments: '',
        outlinks: collectWikiOutlinks(editedContent, pageData.outlinks),
      },
    });
    if (result?.code === 0) {
      handleMarkAsSaved();
    }
  }, [editedContent, handleMarkAsSaved, pageData, updateArtifactPage]);

  const handleBack = useCallback(() => {
    if (!previousEntry) return;
    goBack();
    onSelectArtifact({
      slug: previousEntry.slug,
      page_type: previousEntry.pageType,
      title: previousEntry.title,
    });
  }, [goBack, previousEntry, onSelectArtifact]);

  const handleMarkdownLinkClick = useCallback(
    (pageType: WikiPageType, slug: string) => {
      if (currentEntry?.slug === slug && currentEntry?.pageType === pageType)
        return;

      if (
        currentEntry &&
        pageData &&
        pageData.slug === currentEntry.slug &&
        pageData.title
      ) {
        updateCurrentTitle(pageData.title);
      }

      push({ slug, title: '', pageType });
      onSelectArtifact({ slug, page_type: pageType, title: '' });
    },
    [push, onSelectArtifact, currentEntry, pageData, updateCurrentTitle],
  );

  const handleExport = useCallback(() => {
    downloadMarkdownFile(editedContent, `${title || 'document'}.md`);
  }, [editedContent, title]);

  return (
    <section
      className="size-full min-w-0 flex flex-col"
      aria-busy={isPageLoading}
    >
      <header className="shrink-0 px-5 pt-2 pb-4">
        {canGoBack && (
          <div className="shrink-0 pt-2 pb-2">
            <Button
              variant="ghost"
              size="sm"
              onClick={handleBack}
              className="p-0 bg-transparent hover:bg-transparent text-text-secondary"
            >
              <MoveLeft className="size-4 mr-1" />
              {previousEntry?.title ?? previousEntry?.slug ?? t('common.back')}
            </Button>
          </div>
        )}
        <div className="flex items-start justify-between gap-4">
          {isPageLoading ? (
            <Skeleton className="mt-1 h-9 w-2/3 max-w-md" />
          ) : (
            <h1 className="text-3xl font-semibold text-text-primary">
              {title || selectedArtifact.title}
            </h1>
          )}
          {isPageLoading ? (
            <Skeleton className="size-8 shrink-0" />
          ) : (
            <div className="flex items-center gap-2">
              {isDirty && canEdit ? (
                <>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={handleCancelEdit}
                  >
                    {t('common.cancel')}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    onClick={handleSave}
                    loading={saving}
                  >
                    {t('common.save')}
                  </Button>
                </>
              ) : (
                <Tooltip>
                  <TooltipTrigger asChild>
                    <Button
                      variant="ghost"
                      size="icon"
                      className="size-8"
                      onClick={handleExport}
                    >
                      <Download className="size-4" />
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent>
                    {t('knowledgeCompilation.export')}
                  </TooltipContent>
                </Tooltip>
              )}
            </div>
          )}
        </div>
      </header>

      <div className="flex-1 min-h-0 flex flex-col border-t border-border-button">
        <div className="h-full min-w-0 overflow-y-auto px-8 pb-8 flex flex-col">
          {isPageLoading ? (
            <WikiPageSkeleton />
          ) : (
            <MarkdownEditor
              content={editedContent}
              onChange={handleContentChange}
              wikiOutlinks={pageData?.outlinks}
              onWikiLinkClick={handleMarkdownLinkClick}
              readOnly={!canEdit}
            />
          )}

          {!isPageLoading && referenceDocuments.length > 0 && (
            <div className="mt-8">
              <h3 className="text-sm font-medium text-text-secondary mb-3">
                {t('knowledgeCompilation.sourceDocuments')}
              </h3>
              <ReferenceDocumentList list={referenceDocuments} />
            </div>
          )}
        </div>
      </div>
    </section>
  );
}
