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
import { useCallback, useState } from 'react';

import { StructureKinds, ViewMode } from './constants';
import { DatasetStructureView } from './dataset-structure-view';
import { LlmWikiView } from './llm-wiki-view';
import { NavTreeView } from './nav-tree-view';
import { SkillsView } from './skills-view';

export default function Compilation() {
  const [viewMode, setViewMode] = useState<ViewMode>(ViewMode.LlmWiki);
  const [artifactsOpen, setArtifactsOpen] = useState(true);

  const handleViewModeChange = useCallback((value: ViewMode) => {
    setViewMode(value);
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
