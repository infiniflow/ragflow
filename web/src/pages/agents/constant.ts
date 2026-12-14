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
