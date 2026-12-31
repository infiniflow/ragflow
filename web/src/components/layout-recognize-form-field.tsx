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

import { useTranslate } from '@/hooks/common-hooks';
import { LLMFactory } from '@/constants/llm';
import type { IAddedModel } from '@/interfaces/database/llm';
import { cn } from '@/lib/utils';
import { parseModelValue } from '@/utils/llm-util';
import { camelCase } from 'lodash';
import { ReactNode, useMemo } from 'react';
import { useFormContext, useWatch } from 'react-hook-form';
import { MinerUOptionsFormField } from './mineru-options-form-field';
import { UnlimitedOCROptionsFormField } from './unlimited-ocr-options-form-field';
import { useModelTree } from './model-tree-select';
import { PaddleOCROptionsFormField } from './paddleocr-options-form-field';
import { TreeSelect, TreeSelectNode } from './tree-select';
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from './ui/form';

export const enum ParseDocumentType {
  DeepDOC = 'DeepDOC',
  PlainText = 'Plain Text',
  Docling = 'Docling',
  OpenDataLoader = 'OpenDataLoader',
  TCADPParser = 'TCADP Parser',
  MonkeyOCRv2 = 'MonkeyOCRv2',
}

// Stable reference: useModelTree keys its memoized tree on its identity.
const LayoutRecognizeModelTypes = ['ocr', 'vlm'];
const UnlimitedOCREngine = LLMFactory.UnlimitedOCR.toLowerCase();

function renderExperimentalLeaf(node: TreeSelectNode) {
  return (
    <div className="flex justify-between items-center gap-2 w-full">
      <span className="flex items-center gap-1.5 truncate">{node.label}</span>
      <span className="text-state-error text-sm flex-shrink-0">
        Experimental
      </span>
    </div>
  );
}

const deepDocProviderName = 'DeepDoc';
const deepDocInMemoryRef = 'deepdoc@default@infiniflow';
const minerUProviderNames = ['MinerU', 'MinerU.Net'];
// These PDF engines require a separate layout_recognizer model reference.
const PdfOcrEngines = new Set([
  LLMFactory.XiaomiOCR.toLowerCase(),
  LLMFactory.OvisOCR3.toLowerCase(),
]);

/**
 * Collapses the model layer for providers whose instances each carry a single
 * model (DeepDoc, MinerU), so selecting an instance is enough and the tree
 * shows the operator-defined instance name instead of a generic model name.
 * Instances with more than one model keep their model leaves: hiding the model
 * layer there would make two models on one instance indistinguishable.
 */
function collapseInstanceModels(nodes: TreeSelectNode[]): TreeSelectNode[] {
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

function pdfEngineForProvider(provider: string): string | undefined {
  const engine = provider.toLowerCase();
  if (PdfOcrEngines.has(engine)) return engine;
  switch (engine) {
    case LLMFactory.MinerU.toLowerCase():
    case LLMFactory.MinerUNet.toLowerCase():
      return 'mineru';
    case UnlimitedOCREngine:
    case 'unlimited-ocr':
    case 'unlimited_ocr':
      return UnlimitedOCREngine;
  }
}

function unlimitedOCRNodeID(
  method: string,
  layout: string,
  models: IAddedModel[],
  resourceTenantId?: string,
) {
  const reference = [layout, method].find(
    (value) => value && pdfEngineForProvider(value) !== UnlimitedOCREngine,
  );
  if (!reference) return '';
  const selector = parseModelValue(reference);
  if (
    !selector ||
    reference.includes('#') ||
    pdfEngineForProvider(selector.model_provider) !== UnlimitedOCREngine
  ) {
    return reference;
  }
  // Shared models can have identical names in different tenants.
  const matches = models.filter(
    (model) =>
      (!resourceTenantId ||
        !model.tenant_id ||
        model.tenant_id === resourceTenantId) &&
      pdfEngineForProvider(model.provider_name) === UnlimitedOCREngine &&
      model.name === selector.model_name &&
      model.instance_name === selector.model_instance,
  );
  return matches.length === 1 ? matches[0].model_id : reference;
}

function resolveLayoutSelection(
  value: unknown,
  models: IAddedModel[],
  layout?: { reference: unknown; resourceTenantId?: string },
) {
  const reference =
    typeof layout?.reference === 'string' ? layout.reference.trim() : '';
  const method = typeof value === 'string' ? value : '';
  const selection = method.trim() || reference;
  const provider =
    models.find((model) => model.model_id === selection)?.provider_name ??
    parseModelValue(selection)?.model_provider ??
    selection;
  const engine = pdfEngineForProvider(provider);
  const isUnlimitedOCR = engine === UnlimitedOCREngine;
  return {
    method: method.toLowerCase(),
    isMinerU: !!value && engine === 'mineru',
    isUnlimitedOCR,
    unlimitedOCRNode:
      layout && isUnlimitedOCR
        ? unlimitedOCRNodeID(
            selection,
            reference,
            models,
            layout.resourceTenantId,
          )
        : undefined,
  };
}

export function LayoutRecognizeFormField({
  name = 'parser_config.layout_recognize',
  horizontal = true,
  optionsWithoutLLM,
  label,
  showMineruOptions = true,
  showPaddleocrOptions = true,
  testId,
  resourceTenantId,
  layoutRecognizerField,
}: {
  name?: string;
  horizontal?: boolean;
  optionsWithoutLLM?: { value: string; label: string }[];
  label?: ReactNode;
  showMineruOptions?: boolean;
  showPaddleocrOptions?: boolean;
  testId?: string;
  resourceTenantId?: string;
  layoutRecognizerField?: string;
}) {
  const form = useFormContext();
  // The instance lives in layout_recognizer for both DeepDoc and MinerU, so
  // the tree selection must be derived from it when the method is DeepDoc.
  const instanceField = layoutRecognizerField || '__instance_unused__';
  const watchedInstanceID = useWatch({
    control: form.control,
    name: instanceField,
  });
  const watchedLayoutRecognizer = useWatch({
    control: form.control,
    name: layoutRecognizerField || '__layout_recognizer_unused__',
  });

  const { t } = useTranslate('knowledgeDetails');
  const {
    treeData: modelTree,
    allAddedModels,
    isFetched: modelsFetched,
    isError: modelsError,
  } = useModelTree({
    modelTypes: LayoutRecognizeModelTypes,
    renderLeafLabel: renderExperimentalLeaf,
    resourceTenantId,
  });

  const treeData = useMemo(() => {
    const list = optionsWithoutLLM
      ? optionsWithoutLLM
      : [
          ParseDocumentType.DeepDOC,
          ParseDocumentType.PlainText,
          ParseDocumentType.Docling,
          ParseDocumentType.OpenDataLoader,
          ParseDocumentType.TCADPParser,
          ParseDocumentType.MonkeyOCRv2,
        ]
          .filter(
            (x) =>
              !(
                instanceField !== '__instance_unused__' &&
                x === ParseDocumentType.DeepDOC
              ),
          )
          .map((x) => ({
            label: x === ParseDocumentType.PlainText ? t(camelCase(x)) : x,
            value: x,
          }));

    const prependNodes: TreeSelectNode[] = list.map((x) => ({
      id: x.value,
      title: x.label,
    }));

    const hasInstanceField = instanceField !== '__instance_unused__';
    const models = hasInstanceField
      ? collapseInstanceModels(modelTree)
      : modelTree.filter((node) => !PdfOcrEngines.has(node.id.toLowerCase()));
    // DeepDoc is the default engine for PDF parsing; keep its tree at the top
    // instead of burying it after static options and ranked model providers.
    const deepDocNodes = hasInstanceField
      ? models.filter((node) => node.id === deepDocProviderName)
      : [];
    const otherNodes = hasInstanceField
      ? models.filter((node) => node.id !== deepDocProviderName)
      : models;
    return [...deepDocNodes, ...prependNodes, ...otherNodes];
  }, [modelTree, optionsWithoutLLM, t, instanceField]);

  return (
    <FormField
      control={form.control}
      name={name}
      render={({ field }) => {
        const { method, isMinerU, isUnlimitedOCR, unlimitedOCRNode } =
          resolveLayoutSelection(
            field.value,
            allAddedModels,
            layoutRecognizerField
              ? { reference: watchedLayoutRecognizer, resourceTenantId }
              : undefined,
          );
        const namePrefix = name.split('.').slice(0, -1).join('.');
        const isDeepDocMethod =
          method === ParseDocumentType.DeepDOC.toLowerCase();
        const hasBuiltInNode = allAddedModels.some(
          (model) => model.model_id === ParseDocumentType.DeepDOC.toLowerCase(),
        );
        const hasInMemoryNode = allAddedModels.some(
          (model) => model.model_id === deepDocInMemoryRef,
        );
        // A tree node carries a model_id. Real DeepDoc instances need their
        // instance_id persisted: the backend resolves instance references by
        // tenant_model_instance.id, not by tenant_model.id.
        const instanceIDForNode = (nodeID: string) => {
          if (
            nodeID === ParseDocumentType.DeepDOC.toLowerCase() ||
            nodeID === deepDocInMemoryRef
          ) {
            return nodeID === ParseDocumentType.DeepDOC.toLowerCase()
              ? ''
              : nodeID;
          }
          return (
            allAddedModels.find((model) => model.model_id === nodeID)
              ?.instance_id || nodeID
          );
        };
        const nodeIDForInstance = (instanceID: string) => {
          if (instanceID === deepDocInMemoryRef) {
            return instanceID;
          }
          // Only a real instance reference maps to a node. Legacy model_id
          // values are invalid here and must not appear as a selected node.
          return (
            allAddedModels.find(
              (model) =>
                (model.provider_name === deepDocProviderName ||
                  minerUProviderNames.includes(model.provider_name)) &&
                model.instance_id === instanceID,
            )?.model_id ?? ''
          );
        };
        const nodeIDForLayout = (reference: string) => {
          if (method === 'mineru') {
            return nodeIDForInstance(reference) || reference;
          }
          const selector = parseModelValue(reference);
          if (selector?.model_provider.toLowerCase() !== method) {
            return reference;
          }
          return (
            allAddedModels.find(
              (model) =>
                model.provider_name.toLowerCase() === method &&
                model.name === selector.model_name &&
                model.instance_name === selector.model_instance,
            )?.model_id ?? reference
          );
        };
        const normalizedValue =
          layoutRecognizerField && isDeepDocMethod
            ? typeof watchedInstanceID === 'string' &&
              watchedInstanceID.trim() !== ''
              ? nodeIDForInstance(watchedInstanceID)
              : hasBuiltInNode
                ? ParseDocumentType.DeepDOC.toLowerCase()
                : hasInMemoryNode
                  ? deepDocInMemoryRef
                  : ParseDocumentType.DeepDOC.toLowerCase()
            : layoutRecognizerField &&
                (method === 'mineru' || PdfOcrEngines.has(method)) &&
                typeof watchedLayoutRecognizer === 'string' &&
                watchedLayoutRecognizer.trim() !== ''
              ? nodeIDForLayout(watchedLayoutRecognizer)
              : field.value;
        const handleChange = (value: string) => {
          const selectedProvider = allAddedModels.find(
            (model) => model.model_id === value,
          )?.provider_name;
          if (
            instanceField === '__instance_unused__' ||
            selectedProvider !== deepDocProviderName
          ) {
            const engine = pdfEngineForProvider(
              selectedProvider ?? parseModelValue(value)?.model_provider ?? '',
            );
            if (layoutRecognizerField && engine) {
              form.setValue(name, engine, {
                shouldDirty: true,
                shouldValidate: true,
              });
              form.setValue(layoutRecognizerField, value, {
                shouldDirty: true,
                shouldValidate: true,
              });
            } else {
              field.onChange(value);
              if (layoutRecognizerField) {
                form.setValue(layoutRecognizerField, '', {
                  shouldDirty: true,
                  shouldValidate: true,
                });
              }
            }
            // A parser that is not DeepDoc must not keep a stale instance
            // reference; otherwise the backend would route it back to DeepDoc.
            return;
          }
          form.setValue(name, ParseDocumentType.DeepDOC.toLowerCase(), {
            shouldDirty: true,
            shouldValidate: true,
          });
          form.setValue(instanceField, instanceIDForNode(value), {
            shouldDirty: true,
            shouldValidate: true,
          });
        };
        return (
          <>
            <FormItem className={'items-center space-y-0 '}>
              <div
                className={cn('flex', {
                  'flex-col ': !horizontal,
                  'items-center': horizontal,
                })}
              >
                <FormLabel
                  tooltip={t('layoutRecognizeTip')}
                  className={cn(
                    'text-sm text-text-secondary whitespace-wrap pb-1',
                    {
                      ['w-1/4']: horizontal,
                    },
                  )}
                >
                  {label || t('layoutRecognize')}
                </FormLabel>
                <div className={horizontal ? 'w-3/4' : 'w-full'}>
                  <FormControl>
                    <TreeSelect
                      {...field}
                      value={unlimitedOCRNode ?? normalizedValue}
                      onChange={handleChange}
                      data={treeData}
                      testId={testId}
                      showSearch
                      defaultExpandAll
                      loading={!modelsFetched || modelsError}
                      renderSelected={(node) => {
                        if (!node) return null;
                        return node.label ?? node.title;
                      }}
                    />
                  </FormControl>
                </div>
              </div>
              <div className="flex pt-1">
                <div className={horizontal ? 'w-1/4' : 'w-full'}></div>
                <FormMessage />
              </div>
            </FormItem>
            {showMineruOptions && isMinerU && (
              <MinerUOptionsFormField namePrefix={namePrefix} />
            )}
            {showPaddleocrOptions && <PaddleOCROptionsFormField />}
            {isUnlimitedOCR && (
              <UnlimitedOCROptionsFormField namePrefix={namePrefix} />
            )}
          </>
        );
      }}
    />
  );
}
