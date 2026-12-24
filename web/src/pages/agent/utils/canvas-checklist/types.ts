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

import { RAGFlowNodeType } from '@/interfaces/database/agent';
import { Edge } from '@xyflow/react';

export enum CanvasIssueType {
  InvalidVariable = 'invalidVariable',
  MissingRequired = 'missingRequired',
  Orphan = 'orphan',
}

export type CanvasIssue = {
  nodeId: string;
  toolId?: string;
  nodeName: string;
  operatorLabel: string;
  type: CanvasIssueType;
  messageKey: string;
  messageParams?: Record<string, string>;
  blocksRun?: boolean;
};

export type CanvasChecklistInputs = {
  nodes: RAGFlowNodeType[];
  edges: Edge[];
  editedNodeFormIds: string[];
  memoryIds?: Set<string>;
  modelValidIds?: Set<string>;
  categorizeModelValidIds?: Set<string>;
  scoringModelValidIds?: Set<string>;
  staleDatasetIds?: Set<string>;
  compilationTemplateGroupIds?: Set<string>;
  variables?: Record<string, any>;
};

export type IssueTarget = Pick<
  CanvasIssue,
  'nodeId' | 'toolId' | 'nodeName' | 'operatorLabel'
>;
