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

import { AgentListItemType } from '@/interfaces/database/agent';
import { LucideIcon, Network, Route, Shapes } from 'lucide-react';
import { AgentCategory, FlowType } from './agent';

export type AgentTabCategory =
  | AgentCategory
  | AgentListItemType.CompilationTemplateGroup;

export const FlowTypeConfig: Record<
  FlowType,
  {
    icon: LucideIcon;
    labelKey: string;
    createTitleKey: string;
    color: string;
    canvasCategory: AgentTabCategory;
    supportsTemplates: boolean;
    supportsImport: boolean;
  }
> = {
  [FlowType.Agent]: {
    icon: Network,
    labelKey: 'tabList.workflow',
    createTitleKey: 'createWorkflow',
    color: 'var(--team-member)',
    canvasCategory: AgentCategory.AgentCanvas,
    supportsTemplates: true,
    supportsImport: true,
  },
  [FlowType.Compiler]: {
    icon: Shapes,
    labelKey: 'tabList.compilationOperator',
    createTitleKey: 'createCompilationOperator',
    color: 'var(--team-department)',
    canvasCategory: AgentListItemType.CompilationTemplateGroup,
    supportsTemplates: false,
    supportsImport: false,
  },
  [FlowType.Flow]: {
    icon: Route,
    labelKey: 'tabList.ingestionPipeline',
    createTitleKey: 'createIngestionPipeline',
    color: 'var(--team-group)',
    canvasCategory: AgentCategory.DataflowCanvas,
    supportsTemplates: false,
    supportsImport: true,
  },
};
