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

'use client';

import { KnowledgeBaseFormField } from '@/components/knowledge-base-item';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { FormLabel } from '@/components/ui/form';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import {
  ontologyModelStatusLabel,
  useFetchOntologyModelVersions,
  useFetchOntologyModels,
} from '@/hooks/use-ontology-model-request';
import { IOntologyBinding } from '@/interfaces/database/chat';
import { prefixName } from '@/utils/form';
import { useCallback, useMemo } from 'react';
import { useFormContext, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import {
  OntologyOverrideMode,
  OntologyOverrideModeValue,
  OntologyVersionFollowPublished,
  ontologyBindingPayload,
  ontologyOverrideMode,
} from './ontology-binding';
import { OntologyPreview } from './ontology-preview';

interface KnowledgeLayerProps {
  prefix?: string;
}

/**
 * Which knowledge layer this assistant reads, and how it relates to the
 * deployment's default.
 *
 * The conversation's datasets and this scope answer different questions — "how
 * is this worded in the documents" against "what does the model say exists" —
 * which is why the scope is its own picker rather than the datasets above.
 *
 * The three-way mode is not decoration: "inherit" leaves the template's
 * declaration in force, and "off" is the only way to refuse it for one
 * assistant. A two-state switch could express the override but never its
 * removal, which is exactly the state a deployment default needs to be
 * escapable from.
 */
export function KnowledgeLayer({ prefix = '' }: KnowledgeLayerProps) {
  const { t } = useTranslation();
  const form = useFormContext();

  const bindingPath = prefixName(prefix, 'prompt_config.ontology');
  const binding = useWatch({
    control: form.control,
    name: bindingPath,
  }) as IOntologyBinding | null | undefined;
  const mode = ontologyOverrideMode(binding);

  const { models, loading: modelsLoading } = useFetchOntologyModels();
  const { versions } = useFetchOntologyModelVersions(binding?.model_id);

  const modelOptions = useMemo(
    () =>
      models.map((model) => ({
        label: `${model.name} · ${ontologyModelStatusLabel(model.publish_status)}`,
        value: model.id,
        description: model.version
          ? t('chat.knowledgeLayerModelPublishedVersion', {
              version: model.version,
            })
          : t('chat.knowledgeLayerModelNeverPublished'),
      })),
    [models, t],
  );

  const versionOptions = useMemo(
    () => [
      {
        value: String(OntologyVersionFollowPublished),
        label: t('chat.knowledgeLayerVersionFollowPublished'),
      },
      ...versions.map((version) => ({
        value: String(version.version),
        label: version.is_current
          ? t('chat.knowledgeLayerVersionCurrent', { version: version.version })
          : `v${version.version}`,
      })),
    ],
    [t, versions],
  );

  const writeBinding = useCallback(
    (next: IOntologyBinding | null) => {
      form.setValue(bindingPath, next, {
        shouldDirty: true,
        shouldValidate: true,
      });
    },
    [bindingPath, form],
  );

  const handleModeChange = useCallback(
    (next: string) => {
      writeBinding(
        ontologyBindingPayload(next as OntologyOverrideModeValue, {
          modelId: binding?.model_id,
          modelVersion: binding?.model_version,
          knowledgeDatasetIds: binding?.knowledge_dataset_ids,
          hypergraphRecall: binding?.hypergraph_recall,
        }),
      );
    },
    [binding, writeBinding],
  );

  const handleHypergraphChange = useCallback(
    (checked: boolean) => {
      writeBinding({
        ...(binding ?? {}),
        enabled: true,
        hypergraph_recall: checked,
      });
    },
    [binding, writeBinding],
  );

  const handleModelChange = useCallback(
    (modelId: string) => {
      // The pinned version is dropped on purpose: version numbers belong to one
      // model, and carrying one across would search a snapshot of the structure
      // that is no longer selected.
      writeBinding({
        ...(binding ?? {}),
        enabled: true,
        model_id: modelId,
        model_version: OntologyVersionFollowPublished,
      });
    },
    [binding, writeBinding],
  );

  const handleVersionChange = useCallback(
    (value: string) => {
      writeBinding({
        ...(binding ?? {}),
        enabled: true,
        model_version: Number(value),
      });
    },
    [binding, writeBinding],
  );

  return (
    <div className="space-y-4 rounded-lg border border-border-button p-3">
      <div className="space-y-1">
        <p className="text-sm text-text-primary">{t('chat.knowledgeLayer')}</p>
        <p className="text-xs text-text-secondary">
          {t('chat.knowledgeLayerTip')}
        </p>
      </div>

      <div className="space-y-2">
        <FormLabel>{t('chat.knowledgeLayerMode')}</FormLabel>
        <Select value={mode} onValueChange={handleModeChange}>
          <SelectTrigger className="w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={OntologyOverrideMode.Inherit}>
              {t('chat.knowledgeLayerModeInherit')}
            </SelectItem>
            <SelectItem value={OntologyOverrideMode.On}>
              {t('chat.knowledgeLayerModeOn')}
            </SelectItem>
            <SelectItem value={OntologyOverrideMode.Off}>
              {t('chat.knowledgeLayerModeOff')}
            </SelectItem>
          </SelectContent>
        </Select>
        <p className="text-xs text-text-secondary">
          {t('chat.knowledgeLayerModeHint')}
        </p>
        {mode !== OntologyOverrideMode.Off && (
          <p className="rounded-md border border-border-button bg-bg-base px-3 py-2 text-xs text-text-secondary">
            {t('chat.knowledgeLayerAgenticHint')}
          </p>
        )}
      </div>

      {mode === OntologyOverrideMode.On && (
        <>
          <RAGFlowFormItem
            name={`${bindingPath}.model_id`}
            label={t('chat.knowledgeLayerModel')}
            required
          >
            {() => (
              <SelectWithSearch
                value={binding?.model_id}
                onChange={handleModelChange}
                options={modelOptions}
                loading={modelsLoading}
                placeholder={
                  modelOptions.length
                    ? t('chat.knowledgeLayerModelPlaceholder')
                    : t('chat.knowledgeLayerModelEmpty')
                }
              />
            )}
          </RAGFlowFormItem>

          <RAGFlowFormItem
            name={`${bindingPath}.model_version`}
            label={t('chat.knowledgeLayerVersion')}
            tooltip={t('chat.knowledgeLayerVersionTip')}
          >
            {() => (
              <Select
                value={String(
                  binding?.model_version ?? OntologyVersionFollowPublished,
                )}
                onValueChange={handleVersionChange}
              >
                <SelectTrigger className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {versionOptions.map((option) => (
                    <SelectItem key={option.value} value={option.value}>
                      {option.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
          </RAGFlowFormItem>

          <KnowledgeBaseFormField
            name={`${bindingPath}.knowledge_dataset_ids`}
            label={t('chat.knowledgeLayerKnowledgeScope')}
            tooltip={t('chat.knowledgeLayerKnowledgeScopeTip')}
            allowEmptyDatasets
          />

          <div className="flex items-start justify-between gap-3 rounded-md border border-border-button px-3 py-2">
            <div className="space-y-0.5">
              <FormLabel>{t('chat.knowledgeLayerHypergraph')}</FormLabel>
              <p className="text-xs text-text-secondary">
                {t('chat.knowledgeLayerHypergraphTip')}
              </p>
            </div>
            <Switch
              checked={Boolean(binding?.hypergraph_recall)}
              onCheckedChange={handleHypergraphChange}
              aria-label={t('chat.knowledgeLayerHypergraph')}
            />
          </div>

          <OntologyPreview
            modelId={binding?.model_id}
            modelVersion={binding?.model_version}
            knowledgeDatasetIds={binding?.knowledge_dataset_ids}
            hypergraphRecall={binding?.hypergraph_recall}
          />
        </>
      )}
    </div>
  );
}
