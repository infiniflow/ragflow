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

import {
  ViewMode as PrivateViewMode,
  StructureKinds as PrivateStructureKinds,
  ViewModeLabelKeyMap as PrivateViewModeLabelKeyMap,
  ViewModeIconMap as PrivateViewModeIconMap,
  ProcessingTypeViewModeMap as PrivateProcessingTypeViewModeMap,
  ViewModeGenerateTypeMap as PrivateViewModeGenerateTypeMap,
  ViewModePresenceKindMap as PrivateViewModePresenceKindMap,
} from '@/ee/pages/dataset/compilation/constants';
import { GenerateType, ProcessingType } from '@/constants/knowledge';
import {
  BookOpenText,
  Layers,
  ListIndentDecrease,
  ListTree,
  Waypoints,
  type LucideIcon,
} from 'lucide-react';

enum BaseViewMode {
  LlmWiki = 'llm-wiki',
  Skills = 'skills',
  Tree = 'tree',
  Graph = 'graph',
  MindMap = 'mindmap',
  Ontology = 'ontology',
}

export const ViewMode = { ...BaseViewMode, ...PrivateViewMode };
export type ViewMode = (typeof ViewMode)[keyof typeof ViewMode];

export const VisibleViewModes = Object.values(ViewMode).filter(
  (mode) => mode !== ViewMode.Skills,
);

export enum LeftPanelTab {
  Contents = 'contents',
  Graph = 'graph',
}

export const StructureKinds = [
  ViewMode.Graph,
  ViewMode.Ontology,
  ViewMode.MindMap,
  ...PrivateStructureKinds,
] as const;

export type StructureKind = (typeof StructureKinds)[number];

export const ViewModeLabelKeyMap: Record<ViewMode, string> = {
  [ViewMode.LlmWiki]: 'knowledgeCompilation.llmWiki',
  [ViewMode.Skills]: 'knowledgeCompilation.skills',
  [ViewMode.Tree]: 'knowledgeCompilation.navTree',
  [ViewMode.Graph]: 'knowledgeCompilation.graph',
  [ViewMode.MindMap]: 'knowledgeCompilation.structureMindmap',
  [ViewMode.Ontology]: 'knowledgeCompilation.ontology',
  ...PrivateViewModeLabelKeyMap,
};

export type GenerableViewMode = Exclude<ViewMode, typeof ViewMode.Tree>;

export const ViewModeIconMap: Partial<Record<ViewMode, LucideIcon>> = {
  [ViewMode.LlmWiki]: BookOpenText,
  [ViewMode.Tree]: ListTree,
  [ViewMode.Graph]: Waypoints,
  [ViewMode.MindMap]: ListIndentDecrease,
  [ViewMode.Ontology]: Layers,
  ...PrivateViewModeIconMap,
};

// Dataset-log task_type values that correspond to a compilation view.
// 'wiki'/'RAPTOR'/'GraphRAG' are legacy task types; Tree and PageIndex
// both surface in the Tree/PageIndex view.
export const ProcessingTypeViewModeMap: Record<string, ViewMode> = {
  [ProcessingType.artifact]: ViewMode.LlmWiki,
  [ProcessingType.wiki]: ViewMode.LlmWiki,
  [ProcessingType.raptor]: ViewMode.Tree,
  [ProcessingType.tree]: ViewMode.Tree,
  [ProcessingType.pageIndex]: ViewMode.Tree,
  [ProcessingType.knowledgeGraph]: ViewMode.Graph,
  GraphRAG: ViewMode.Graph,
  [ProcessingType.mindmap]: ViewMode.MindMap,
  ...PrivateProcessingTypeViewModeMap,
};

export const ViewModeGenerateTypeMap: Record<GenerableViewMode, GenerateType> =
  {
    [ViewMode.LlmWiki]: GenerateType.Artifact,
    [ViewMode.Skills]: GenerateType.ToSkills,
    [ViewMode.Graph]: GenerateType.KnowledgeGraph,
    [ViewMode.MindMap]: GenerateType.MindMap,
    // An ontology template compiles through the graph pipeline, so it shares
    // the graph trace and the graph generate action.
    [ViewMode.Ontology]: GenerateType.KnowledgeGraph,
    ...PrivateViewModeGenerateTypeMap,
  };

// ViewModePresenceKindMap names the compiled kind each view probes through
// /datasets/:id/compilation/presence. Skills has no dot (the menu hides it) and
// enterprise view modes contribute their own entry.
export const ViewModePresenceKindMap: Partial<Record<ViewMode, string>> = {
  [ViewMode.LlmWiki]: 'wiki',
  [ViewMode.Tree]: 'tree',
  [ViewMode.Graph]: 'graph',
  [ViewMode.MindMap]: 'mindmap',
  [ViewMode.Ontology]: 'ontology',
  ...PrivateViewModePresenceKindMap,
};

// firstAvailableViewMode returns the first artifact view in menu order whose
// compiled kind has data, used to open the artifacts page on something that
// actually exists instead of the hardcoded default.
export function firstAvailableViewMode(
  presence: Record<string, boolean>,
): ViewMode | null {
  for (const mode of VisibleViewModes) {
    const kind = ViewModePresenceKindMap[mode];
    if (kind && presence[kind]) {
      return mode;
    }
  }
  return null;
}
