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

import { SidebarPageFrame } from '@/components/sidebar-page-frame';
import { autoSelectFirstAvailableView } from '@/ee/constants/feature-flags';
import { useCompilationPresence } from '@/hooks/use-knowledge-request';
import { useCallback, useState } from 'react';

import { firstAvailableViewMode, StructureKinds, ViewMode } from './constants';
import { DatasetStructureView } from './dataset-structure-view';
import { LlmWikiView } from './llm-wiki-view';
import { NavTreeView } from './nav-tree-view';
import { SkillsView } from './skills-view';

export default function Compilation() {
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
      {viewMode === ViewMode.LlmWiki && <LlmWikiView {...viewProps} />}
      {viewMode === ViewMode.Skills && <SkillsView />}
      {viewMode === ViewMode.Tree && <NavTreeView {...viewProps} />}
      {structureKind && (
        <DatasetStructureView kind={structureKind} {...viewProps} />
      )}
    </SidebarPageFrame>
  );
}
