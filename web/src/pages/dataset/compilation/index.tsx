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

import BackButton from '@/components/back-button';
import { OntologyModelsSheet } from '@/components/ontology-models-sheet';
import { RAGFlowAvatar } from '@/components/ragflow-avatar';
import { SidebarPageFrame } from '@/components/sidebar-page-frame';
import { autoSelectFirstAvailableView } from '@/ee/constants/feature-flags';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import {
  useCompilationPresence,
  useFetchKnowledgeBaseConfiguration,
} from '@/hooks/use-knowledge-request';
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useParams } from 'react-router';

import { firstAvailableViewMode, StructureKinds, ViewMode } from './constants';
import { DatasetStructureView } from './dataset-structure-view';
import { LlmWikiView } from './llm-wiki-view';
import { NavTreeView } from './nav-tree-view';
import { SkillsView } from './skills-view';

export default function Compilation() {
  const { t } = useTranslation();
  const { id } = useParams();
  const { navigateToDataFile } = useNavigatePage();
  const { data: knowledgeBase } = useFetchKnowledgeBaseConfiguration();
  const presence = useCompilationPresence();
  const [selectedViewMode, setSelectedViewMode] = useState<ViewMode | null>(
    null,
  );
  const [artifactsOpen, setArtifactsOpen] = useState(true);

  // Until the user picks a view, the enterprise page opens the first artifact
  // that actually has data once presence is known; community keeps the wiki
  // view default (empty state).
  const viewMode =
    selectedViewMode ??
    (autoSelectFirstAvailableView ? firstAvailableViewMode(presence) : null) ??
    ViewMode.LlmWiki;

  const handleViewModeChange = useCallback((value: ViewMode) => {
    setSelectedViewMode(value);
  }, []);

  const handleBack = useCallback(() => {
    if (id) {
      navigateToDataFile(id)();
    }
  }, [id, navigateToDataFile]);

  const structureKind = StructureKinds.find((kind) => kind === viewMode);
  const viewProps = {
    viewMode,
    artifactsOpen,
    onArtifactsOpenChange: setArtifactsOpen,
    onViewModeChange: handleViewModeChange,
  };

  return (
    <SidebarPageFrame
      className="pl-0"
      containerClassName="max-w-none"
      contentPanelClassName="pb-0 !pr-0 pt-0"
    >
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border-button pb-3">
          <div className="flex min-w-0 items-center gap-3">
            <BackButton onClick={handleBack}>{t('common.back')}</BackButton>
            <RAGFlowAvatar
              avatar={knowledgeBase?.avatar}
              name={knowledgeBase?.name}
              className="size-10 rounded-lg"
            />
            <h2 className="min-w-0 truncate text-xl font-medium text-text-primary">
              {knowledgeBase?.name}
              {t('knowledgeCompilation.compilationTitleSuffix')}
            </h2>
          </div>

          {/* The artifacts below were produced by a model at some version. This is
              the way from the output back to the contract that produced it. The
              view selector itself lives in the view's own navigation, so this
              header keeps only what the views cannot answer. */}
          {viewMode === ViewMode.Ontology && <OntologyModelsSheet />}
        </header>

        {viewMode === ViewMode.LlmWiki && <LlmWikiView {...viewProps} />}
        {viewMode === ViewMode.Skills && <SkillsView />}
        {viewMode === ViewMode.Tree && <NavTreeView {...viewProps} />}
        {structureKind && (
          <DatasetStructureView kind={structureKind} {...viewProps} />
        )}
      </div>
    </SidebarPageFrame>
  );
}
