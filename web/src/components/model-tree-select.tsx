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

import LLMLabel, { MissingModelLabel } from '@/components/llm-select/llm-label';
import { LlmIcon } from '@/components/svg-icon';
import { ModelSharingBadge } from '@/ee/components/model-sharing-badge';
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form';
import { ModelTypeProviderMap } from '@/constants/llm';
import { ModelReferenceSelect } from '@/ee/components/model-reference-select';
import {
  useFetchAllAddedModels,
  useModelValidIds,
} from '@/hooks/use-llm-request';
import {
  useFetchTenantInfo,
  useFetchUserInfo,
} from '@/hooks/use-user-setting-request';
import { IAddedModel } from '@/interfaces/database/llm';
import { buildModelValue, getRealModelName } from '@/utils/llm-util';
import { forwardRef, useCallback, useEffect, useMemo } from 'react';
import { useFormContext, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { TreeSelect, TreeSelectNode } from './tree-select';

/** Maps form field names to their supported model types */
export const ModelTypeMap: Record<string, string[]> = {
  llm_id: ['chat', 'vlm'],
  decision_id: ['decision'],
  embd_id: ['embedding'],
  scoring_id: ['scoring'],
  img2txt_id: ['vlm'],
  asr_id: ['asr'],
  rerank_id: ['rerank'],
  tts_id: ['tts'],
  ocr_id: ['ocr'],
};

/** The type/provider predicate shared by buildModelTree and useModelTree. */
function filterAddedModels(
  allModels: IAddedModel[],
  modelTypes: string[],
  providers?: string[],
  requireModelId = false,
): IAddedModel[] {
  return allModels.filter(
    (m) =>
      (!requireModelId || Boolean(m.model_id)) &&
      m.model_type?.some((t) => modelTypes.includes(t)) &&
      (!providers?.length || providers.includes(m.provider_name)),
  );
}

export function buildModelTree(
  allModels: IAddedModel[],
  modelTypes: string[],
  tenantId?: string,
  renderLeafLabel?: (
    node: TreeSelectNode,
    model: IAddedModel,
  ) => React.ReactNode,
  providers?: string[],
  requireModelId = false,
  currentUserId?: string,
): TreeSelectNode[] {
  const filtered = filterAddedModels(
    allModels,
    modelTypes,
    providers,
    requireModelId,
  );

  const seenLeafIds = new Set<string>();
  const providerMap = new Map<
    string,
    Map<
      string,
      {
        providerId: string;
        instanceId: string;
        instanceName: string;
        models: IAddedModel[];
      }
    >
  >();
  for (const model of filtered) {
    let instances = providerMap.get(model.provider_name);
    if (!instances) {
      instances = new Map();
      providerMap.set(model.provider_name, instances);
    }
    const instanceKey = `${model.provider_id}||${model.instance_id}`;
    let instance = instances.get(instanceKey);
    if (!instance) {
      instance = {
        providerId: model.provider_id,
        instanceId: model.instance_id,
        instanceName: model.instance_name,
        models: [],
      };
      instances.set(instanceKey, instance);
    }
    instance.models.push(model);
  }

  return Array.from(providerMap.entries()).map(([provider, instances]) => ({
    id: provider,
    title: provider,
    children: Array.from(instances.values()).map(
      ({ providerId, instanceId, instanceName, models }) => {
        const source = models[0]!;
        return {
          id: `${provider}||${providerId}||${instanceId}`,
          title: instanceName,
          label: (
            <span className="flex min-w-0 items-center gap-1.5">
              <span className="truncate">{instanceName}</span>
              <ModelSharingBadge
                tenantName={source.tenant_name}
                tenantId={source.tenant_id}
                currentTenantId={tenantId}
                userId={source.user_id}
                nickname={source.nickname}
                currentUserId={currentUserId}
              />
            </span>
          ),
          searchKeywords: [
            source.nickname,
            source.tenant_name,
            source.user_id,
          ].filter((value): value is string => Boolean(value?.trim())),
          children: models.reduce<TreeSelectNode[]>((acc, m) => {
            const modelName = getRealModelName(m.name);

            const id =
              m.model_id ||
              buildModelValue({
                model_name: modelName,
                model_instance: m.instance_name,
                model_provider: m.provider_name,
              });
            if (seenLeafIds.has(id)) return acc;
            seenLeafIds.add(id);
            const leafNode: TreeSelectNode = {
              id,
              title: modelName,
              label: (
                // Mirrors the selected-value display (LLMLabel): provider icon,
                // medium-weight model name, then the instance name in the
                // secondary color, so an option looks identical open or chosen.
                <span className="flex min-w-0 items-center gap-1.5">
                  <LlmIcon
                    name={m.provider_name}
                    width={22}
                    height={22}
                    imgClass="size-[22px] flex-shrink-0"
                  />
                  <span className="font-medium truncate">{modelName}</span>
                  {m.instance_name && (
                    <span className="text-text-secondary truncate flex-shrink-0">
                      {m.instance_name}
                    </span>
                  )}
                </span>
              ),
              data: {
                provider_name: m.provider_name,
                instance_name: m.instance_name,
                model_name: modelName,
                tenant_id: m.tenant_id,
                tenant_name: m.tenant_name,
              },
            };
            if (renderLeafLabel) {
              leafNode.label = renderLeafLabel(leafNode, m);
            }
            acc.push(leafNode);
            return acc;
          }, []),
        };
      },
    ),
  }));
}

export interface UseModelTreeOptions {
  modelTypes?: string[];
  /**
   * Effective provider restriction. The ModelTypeProviderMap fallback stays
   * with ModelTreeSelect, so callers that pass nothing get every provider.
   */
  providers?: string[];
  requireModelId?: boolean;
  renderLeafLabel?: (
    node: TreeSelectNode,
    model: IAddedModel,
  ) => React.ReactNode;
  resourceTenantId?: string;
  accessUserId?: string;
  ownerTenantId?: string;
  /**
   * Set where the tenant endpoint is not part of the page's contract (e.g.
   * the admin gateway, which serves every tenant). Tenant labels are then
   * not rendered.
   */
  skipTenantInfo?: boolean;
}

/**
 * Fetch + filter + tree assembly shared by ModelTreeSelect and the pickers
 * that need the query result itself: layout_recognize derives the selected
 * provider from allAddedModels, and the image OCR radio drives its state
 * machine from the flat list and the request state. Array options must be
 * stable references (module constants) — the memoized tree keys on their
 * identity, and a fresh array per render would reset TreeSelect expansion on
 * every parent render.
 */
export function useModelTree({
  modelTypes = ModelTypeMap.llm_id,
  providers,
  requireModelId = false,
  renderLeafLabel,
  resourceTenantId,
  accessUserId,
  ownerTenantId,
  skipTenantInfo = false,
}: UseModelTreeOptions = {}) {
  const {
    data: allAddedModels,
    isFetched,
    isError,
  } = useFetchAllAddedModels(
    undefined,
    resourceTenantId ?? ownerTenantId,
    accessUserId,
  );
  const { data: tenantInfo } = useFetchTenantInfo(!skipTenantInfo);
  const { data: userInfo } = useFetchUserInfo(!skipTenantInfo);
  const currentUserId = skipTenantInfo ? undefined : userInfo?.id;

  const models = useMemo(
    () =>
      filterAddedModels(allAddedModels, modelTypes, providers, requireModelId),
    [allAddedModels, modelTypes, providers, requireModelId],
  );

  const treeData = useMemo(
    () =>
      buildModelTree(
        allAddedModels,
        modelTypes,
        tenantInfo?.tenant_id,
        renderLeafLabel,
        providers,
        requireModelId,
        currentUserId,
      ),
    [
      allAddedModels,
      modelTypes,
      tenantInfo?.tenant_id,
      renderLeafLabel,
      providers,
      requireModelId,
      currentUserId,
    ],
  );

  return { treeData, models, allAddedModels, isFetched, isError };
}

export interface ModelTreeSelectProps {
  modelTypes?: string[];
  /**
   * Restricts the tree to these providers. Defaults to whatever
   * ModelTypeProviderMap declares for the selected types, so a caller that
   * picks modelTypes automatically inherits the provider restriction.
   */
  providers?: string[];
  dropdownHeader?: React.ReactNode;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  value?: string;
  onChange?: (value: string) => void;
  disabled?: boolean;
  placeholder?: string;
  showSearch?: boolean;
  allowClear?: boolean;
  className?: string;
  renderSelected?: (node: TreeSelectNode | undefined) => React.ReactNode;
  testId?: string;
  resourceTenantId?: string;
  accessUserId?: string;
  ownerTenantId?: string;
  skipTenantInfo?: boolean;
}

export interface DirectModelTreeSelectProps extends ModelTreeSelectProps {
  requireModelId?: boolean;
}

export const DirectModelTreeSelect = forwardRef<
  HTMLButtonElement,
  DirectModelTreeSelectProps
>(function DirectModelTreeSelect(
  {
    modelTypes = ModelTypeMap.llm_id,
    providers,
    requireModelId = false,
    dropdownHeader,
    open,
    onOpenChange,
    value,
    onChange,
    disabled,
    placeholder,
    showSearch = true,
    allowClear = false,
    className,
    renderSelected,
    testId,
    resourceTenantId,
    accessUserId,
    ownerTenantId,
    skipTenantInfo = false,
  },
  ref,
) {
  // An explicit prop wins; otherwise inherit the restriction declared for the
  // type, so the default-model page and the chat settings agree without each
  // call site having to remember.
  const allowedProviders = useMemo(() => {
    if (providers) return providers;
    for (const type of modelTypes) {
      const declared = ModelTypeProviderMap[type];
      if (declared) return declared;
    }
    return undefined;
  }, [providers, modelTypes]);

  const {
    treeData,
    isFetched: modelsFetched,
    isError: modelsError,
  } = useModelTree({
    modelTypes,
    providers: allowedProviders,
    resourceTenantId,
    accessUserId,
    ownerTenantId,
    requireModelId,
    skipTenantInfo,
  });

  // Backward compatibility: map legacy concatenated ids
  // ("modelName@instanceName@providerName") to new model_id-based ids so
  // that previously persisted values still display correctly.
  const legacyIdMap = useMemo(() => {
    const map = new Map<string, string>();
    const walk = (nodes: TreeSelectNode[]) => {
      for (const node of nodes) {
        if (node.children?.length) {
          walk(node.children);
        } else if (node.data) {
          const legacyId = buildModelValue({
            model_name: node.data.model_name,
            model_instance: node.data.instance_name,
            model_provider: node.data.provider_name,
          });
          map.set(legacyId, node.id);
        }
      }
    };
    walk(treeData);
    return map;
  }, [treeData]);

  const normalizedValue = useMemo(() => {
    if (!value) return value;
    return legacyIdMap.get(value) ?? value;
  }, [value, legacyIdMap]);

  const defaultRenderSelected = useCallback(
    (node: TreeSelectNode | undefined) => {
      if (!node?.data) return <span className="truncate">{value}</span>;
      return (
        <LLMLabel
          value={buildModelValue({
            model_name: node.data.model_name,
            model_instance: node.data.instance_name,
            model_provider: node.data.provider_name,
          })}
          resourceTenantId={resourceTenantId ?? ownerTenantId}
        />
      );
    },
    [value, resourceTenantId, ownerTenantId],
  );

  // The persisted model no longer matches any added model (e.g. it was
  // deleted from the provider) — keep it visible with a warning marker
  // instead of rendering a blank select. Prefer the readable model name over
  // the raw composite id.
  const renderMissingModel = useCallback(
    (missingValue: string) => (
      <MissingModelLabel
        value={missingValue}
        resourceTenantId={resourceTenantId ?? ownerTenantId}
      />
    ),
    [resourceTenantId, ownerTenantId],
  );

  return (
    <TreeSelect
      ref={ref}
      data={treeData}
      dropdownHeader={dropdownHeader}
      open={open}
      onOpenChange={onOpenChange}
      value={normalizedValue}
      onChange={onChange}
      placeholder={placeholder}
      disabled={disabled}
      showSearch={showSearch}
      allowClear={allowClear}
      defaultExpandAll
      className={className}
      renderSelected={renderSelected ?? defaultRenderSelected}
      renderMissingValue={renderMissingModel}
      loading={!modelsFetched || modelsError}
      testId={testId}
    />
  );
});

export const ModelTreeSelect = forwardRef<
  HTMLButtonElement,
  ModelTreeSelectProps
>(function ModelTreeSelect(props, ref) {
  const modelTypes = props.modelTypes ?? ModelTypeMap.llm_id;
  return (
    <ModelReferenceSelect
      {...props}
      modelTypes={modelTypes}
      ownerTenantId={props.ownerTenantId ?? props.resourceTenantId}
      directModelSelect={DirectModelTreeSelect}
      ref={ref}
    />
  );
});

export interface ModelTreeSelectFormFieldProps extends ModelTreeSelectProps {
  name?: string;
  label?: string;
  tooltip?: string;
  required?: boolean;
}

export function ModelTreeSelectFormField({
  name = 'llm_id',
  label,
  tooltip,
  required,
  ...rest
}: ModelTreeSelectFormFieldProps) {
  const form = useFormContext();
  const { t } = useTranslation();
  const modelTypes = rest.modelTypes ?? ModelTypeMap.llm_id;
  const { isSettled: modelsSettled } = useModelValidIds(
    modelTypes,
    rest.resourceTenantId ?? rest.ownerTenantId,
    rest.accessUserId,
    !rest.skipTenantInfo,
  );
  const value = useWatch({ control: form.control, name });

  // `form` from context is a new object on every provider render, so it must
  // not be an effect dependency — `trigger` is a stable control method. With
  // `form` in the deps, each trigger() emits formState updates that re-render
  // the provider, which recreates `form`, which refires this effect: an
  // infinite validation loop whenever the field keeps failing validation.
  const trigger = form.trigger;

  // A persisted value never fires onChange validation, so once the model list
  // has loaded, revalidate explicitly — it may reference a model that has
  // since been deleted, and the error should be visible before submit.
  useEffect(() => {
    if (!modelsSettled || !value) return;
    trigger(name);
  }, [trigger, modelsSettled, name, value]);

  return (
    <FormField
      control={form.control}
      name={name}
      render={({ field }) => (
        <FormItem>
          {label && (
            <FormLabel required={required} tooltip={tooltip}>
              {label}
            </FormLabel>
          )}
          <FormControl>
            <ModelTreeSelect
              {...rest}
              ref={field.ref}
              value={field.value}
              onChange={field.onChange}
              placeholder={rest.placeholder ?? t('common.pleaseSelect')}
            />
          </FormControl>
          <FormMessage />
        </FormItem>
      )}
    />
  );
}

/*
 * Upstream (oss/main) edit note — enterprise fork.
 * The default tree leaf label in `buildModelTree` now renders the model name
 * with `font-medium` to match the selected-value display (`LLMLabel`), so a
 * dropdown option looks the same open as it does after selection. This is an
 * unavoidable edit to an OSS-synced file (no enterprise overlay seam exists
 * for the default leaf label); preserve it when merging from upstream.
 */
