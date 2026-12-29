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

import { AgentCategory, FlowType } from '@/constants/agent';
import { AgentListItemType } from '@/interfaces/database/agent';
import {
  Box,
  ChartPie,
  Component,
  MessageCircleCode,
  PencilRuler,
  Sparkle,
} from 'lucide-react';

export const AgentTabs = [
  FlowType.Compiler,
  FlowType.Flow,
  FlowType.Agent,
] as const;

export enum TemplateMenuItemKey {
  Recommended = 'Recommended',
  Agent = 'Agent',
  CustomerSupport = 'Customer Support',
  Marketing = 'Marketing',
  ConsumerApp = 'Consumer App',
  Other = 'Other',
}

export const TemplateMenuItems = [
  {
    icon: Sparkle,
    labelKey: 'recommended',
    key: TemplateMenuItemKey.Recommended,
  },
  {
    icon: Box,
    labelKey: 'agent',
    key: TemplateMenuItemKey.Agent,
  },
  {
    icon: MessageCircleCode,
    labelKey: 'customerSupport',
    key: TemplateMenuItemKey.CustomerSupport,
  },
  {
    icon: ChartPie,
    labelKey: 'marketing',
    key: TemplateMenuItemKey.Marketing,
  },
  {
    icon: Component,
    labelKey: 'consumerApp',
    key: TemplateMenuItemKey.ConsumerApp,
  },
  {
    icon: PencilRuler,
    labelKey: 'other',
    key: TemplateMenuItemKey.Other,
  },
] as const;

/**
 * Map canvas_category → FlowType for resolving icons in agent cards.
 */
export const CanvasCategoryToFlowType: Record<string, FlowType> = {
  [AgentCategory.AgentCanvas]: FlowType.Agent,
  [AgentCategory.DataflowCanvas]: FlowType.Flow,
  [AgentListItemType.CompilationTemplateGroup]: FlowType.Compiler,
};
