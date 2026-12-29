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

import { LLMFactory } from '@/constants/llm';
import { parseModelValue } from '@/utils/llm-util';
import type { TreeSelectNode } from './tree-select';

export const deepDocProviderName = 'DeepDoc';
export const deepDocInMemoryRef = 'deepdoc@default@infiniflow';
export const minerUProviderNames = ['MinerU', 'MinerU.Net'];

const xiaomiOCREngine = LLMFactory.XiaomiOCR.toLowerCase();
const ovisOCR2Engine = LLMFactory.OvisOCR2.toLowerCase();
export const wholePageOCREngines = [xiaomiOCREngine, ovisOCR2Engine];

export interface LayoutRecognizeModelEntry {
  model_id: string;
  provider_name: string;
  instance_id?: string;
  name?: string;
  instance_name?: string;
}

export function pdfEngineForProvider(provider: string): string | undefined {
  const lower = provider.toLowerCase();
  if (
    lower === LLMFactory.MinerU.toLowerCase() ||
    lower === LLMFactory.MinerUNet.toLowerCase()
  ) {
    return 'mineru';
  }
  if (wholePageOCREngines.includes(lower)) {
    return lower;
  }
  return undefined;
}

/**
 * Collapses the model layer for providers whose instances each carry a single
 * model (DeepDoc, MinerU), so selecting an instance is enough and the tree
 * shows the operator-defined instance name instead of a generic model name.
 * Instances with more than one model keep their model leaves: hiding the model
 * layer there would make two models on one instance indistinguishable.
 */
export function collapseInstanceModels(
  nodes: TreeSelectNode[],
): TreeSelectNode[] {
  const collapsedProviders = [deepDocProviderName, ...minerUProviderNames];
  return nodes.map((node) => {
    if (!collapsedProviders.includes(node.id) || !node.children?.length) {
      return node;
    }
    return {
      ...node,
      children: node.children.map((instance) => {
        const models = instance.children;
        if (!models || models.length !== 1) return instance;
        const model = models[0];
        return {
          id: model.id,
          title: instance.title,
          label: instance.label,
          searchKeywords: instance.searchKeywords,
          disabled: instance.disabled,
        };
      }),
    };
  });
}

export function buildPickerModelNodes(
  modelTree: TreeSelectNode[],
  hasInstanceField: boolean,
): { deepDocNodes: TreeSelectNode[]; otherNodes: TreeSelectNode[] } {
  const models = hasInstanceField
    ? collapseInstanceModels(modelTree)
    : modelTree.filter(
        (node) => !wholePageOCREngines.includes(node.id.toLowerCase()),
      );
  if (!hasInstanceField) {
    return { deepDocNodes: [], otherNodes: models };
  }
  return {
    deepDocNodes: models.filter((node) => node.id === deepDocProviderName),
    otherNodes: models.filter((node) => node.id !== deepDocProviderName),
  };
}

export function resolveFieldProvider(
  allAddedModels: LayoutRecognizeModelEntry[],
  fieldValue: unknown,
): unknown {
  if (typeof fieldValue !== 'string') {
    return fieldValue;
  }
  return (
    allAddedModels.find((model) => model.model_id === fieldValue)
      ?.provider_name ??
    parseModelValue(fieldValue)?.model_provider ??
    fieldValue
  );
}

export function instanceIDForDeepDocNode(
  allAddedModels: LayoutRecognizeModelEntry[],
  nodeID: string,
  deepDocLower: string,
): string {
  if (nodeID === deepDocLower) {
    return '';
  }
  if (nodeID === deepDocInMemoryRef) {
    return nodeID;
  }
  return (
    allAddedModels.find((model) => model.model_id === nodeID)?.instance_id ||
    nodeID
  );
}

function nodeIDForInstance(
  allAddedModels: LayoutRecognizeModelEntry[],
  instanceID: string,
): string {
  if (instanceID === deepDocInMemoryRef) {
    return instanceID;
  }
  return (
    allAddedModels.find(
      (model) =>
        (model.provider_name === deepDocProviderName ||
          minerUProviderNames.includes(model.provider_name)) &&
        model.instance_id === instanceID,
    )?.model_id ?? ''
  );
}

function nodeIDForLayout(
  allAddedModels: LayoutRecognizeModelEntry[],
  method: string,
  reference: string,
): string {
  if (method === 'mineru') {
    return nodeIDForInstance(allAddedModels, reference) || reference;
  }
  const selector = parseModelValue(reference);
  const provider = selector?.model_provider.toLowerCase() ?? '';
  if (!selector || !wholePageOCREngines.includes(provider)) {
    return reference;
  }
  return (
    allAddedModels.find(
      (model) =>
        model.provider_name.toLowerCase() === provider &&
        model.name === selector.model_name &&
        model.instance_name === selector.model_instance,
    )?.model_id ?? reference
  );
}

export function resolveLayoutRecognizeValue({
  allAddedModels,
  fieldValue,
  layoutRecognizerField,
  watchedInstanceID,
  watchedLayoutRecognizer,
  deepDocLower,
}: {
  allAddedModels: LayoutRecognizeModelEntry[];
  fieldValue: unknown;
  layoutRecognizerField?: string;
  watchedInstanceID: unknown;
  watchedLayoutRecognizer: unknown;
  deepDocLower: string;
}): unknown {
  if (!layoutRecognizerField || typeof fieldValue !== 'string') {
    return fieldValue;
  }
  const method = fieldValue.toLowerCase();
  if (method === deepDocLower) {
    if (typeof watchedInstanceID === 'string' && watchedInstanceID.trim() !== '') {
      return nodeIDForInstance(allAddedModels, watchedInstanceID);
    }
    if (allAddedModels.some((model) => model.model_id === deepDocLower)) {
      return deepDocLower;
    }
    if (allAddedModels.some((model) => model.model_id === deepDocInMemoryRef)) {
      return deepDocInMemoryRef;
    }
    return deepDocLower;
  }
  const usesLayoutRef =
    method === 'mineru' || wholePageOCREngines.includes(method);
  if (
    usesLayoutRef &&
    typeof watchedLayoutRecognizer === 'string' &&
    watchedLayoutRecognizer.trim() !== ''
  ) {
    return nodeIDForLayout(allAddedModels, method, watchedLayoutRecognizer);
  }
  return fieldValue;
}
