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

import { GenerateType } from '@/constants/knowledge';
import {
  useGenerateStatus,
  useTraceRunData,
} from '@/hooks/use-dataset-generate';
import {
  useFetchArtifactTopicList,
  useFetchKnowledgeBaseConfiguration,
} from '@/hooks/use-knowledge-request';
import { useState } from 'react';

import {
  CompilationViewLayout,
  CompilationViewProps,
} from './compilation-view-layout';
import { LeftPanelTab, ViewMode } from './constants';
import CompilationEmptyState from './empty-state';
import { useCompilationArtifact } from './hooks/use-compilation-artifact';
import { useRunEndEffect } from './hooks/use-run-end-effect';
import { CompilationLoadingCard } from './loading-card';
import { WikiLeftPanel } from './wiki-left-panel';
import { WikiDetailContent } from '@/ee/pages/dataset/compilation/wiki-detail-content';

export function LlmWikiView(viewProps: CompilationViewProps) {
  const [leftTab, setLeftTab] = useState<LeftPanelTab>(LeftPanelTab.Contents);
  useFetchKnowledgeBaseConfiguration();
  const { topics, loading: topicListLoading } = useFetchArtifactTopicList();
  const { selectedArtifact, handleSelectArtifact, clearSelectedArtifact } =
    useCompilationArtifact();

  const { data: artifactRunData } = useTraceRunData(GenerateType.Artifact);
  const { status: artifactStatus } = useGenerateStatus(artifactRunData);

  useRunEndEffect(artifactStatus);

  const handleLeftTabChange = (value: string) => {
    setLeftTab(value as LeftPanelTab);
  };

  const isLoading = topicListLoading && topics.length === 0;
  const isEmpty = topics.length === 0 && !topicListLoading;

  if (isLoading) {
    return (
      <CompilationViewLayout {...viewProps}>
        <CompilationLoadingCard />
      </CompilationViewLayout>
    );
  }

  if (isEmpty) {
    return (
      <CompilationViewLayout {...viewProps}>
        <CompilationEmptyState type={ViewMode.LlmWiki} data={artifactRunData} />
      </CompilationViewLayout>
    );
  }

  return (
    <CompilationViewLayout
      {...viewProps}
      defaultLeftSize={25}
      showRightPanel={Boolean(selectedArtifact)}
      navigation={
        <WikiLeftPanel
          tab={leftTab}
          onTabChange={handleLeftTabChange}
          selectedArtifact={selectedArtifact}
          onSelectArtifact={handleSelectArtifact}
          onClearArtifact={clearSelectedArtifact}
        />
      }
    >
      {selectedArtifact && (
        <WikiDetailContent
          selectedArtifact={selectedArtifact}
          onSelectArtifact={handleSelectArtifact}
        />
      )}
    </CompilationViewLayout>
  );
}
