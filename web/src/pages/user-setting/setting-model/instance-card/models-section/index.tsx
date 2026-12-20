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

import { ConfirmDeleteDialog } from '@/components/confirm-delete-dialog';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { SearchInput } from '@/components/ui/input';
import { useCommonTranslation, useTranslate } from '@/hooks/common-hooks';
import { useFetchInstanceModels } from '@/hooks/use-llm-request';
import { IProviderModelItem } from '@/interfaces/request/llm';
import {
  ListMinus,
  ListPlus,
  Loader2,
  MoreHorizontal,
  Plus,
  Search,
  ShieldCheck,
} from 'lucide-react';
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';
import { modelNameKey } from '@/utils/llm-util';
import { AddCustomModelDialog } from '../add-custom-model-dialog';
import { mapModelKey } from '../available-models';
import { ModelRow } from './components/model-row';
import { TagFilterButton } from './components/tag-filter-button';
import {
  DRAFT_INSTANCE_SENTINEL,
  useModelEdit,
  useModelMutations,
  useModelVerify,
  useModelsCatalog,
  useModelsDerived,
  useModelsFilter,
  useResolveCreds,
} from './hooks';
import { ModelsSectionProps } from './interface';

export function ModelsSection(props: ModelsSectionProps) {
  const { t } = useTranslation();
  const { t: tSetting } = useTranslate('setting');
  const { t: tc } = useCommonTranslation();

  const {
    providerName,
    instanceName,
    instance,
    hideActions = false,
    hideIfEmpty = false,
    getFormValues,
    verifyTransform,
    instanceDetailsLoaded,
    onBlurSuppressChange,
    onInstanceModelsChange,
    onInstanceModelsEdited,
    onInstanceModelsStatusChange,
  } = props;

  const isDraftInstance =
    !instanceName || instanceName === DRAFT_INSTANCE_SENTINEL;

  // 1. Credentials for catalog / verify / batch calls.
  const { resolveCreds } = useResolveCreds(
    providerName,
    instance,
    getFormValues,
  );

  // Snapshot of the current api_key so `useModelsCatalog` can gate the
  // auto-fetch for VolcEngine on the user actually having typed one.
  // Recomputed on every render so the effect re-runs as soon as the
  // form value lands.
  const currentCreds = resolveCreds();

  // 2. Per-instance saved models (shared by catalog, derived, verify).
  // Use persisted IDs so same-named instances under different providers do
  // not resolve to each other's models or share a React Query cache entry.
  const providerID = isDraftInstance ? '' : (instance?.provider_id ?? '');
  const instanceID = isDraftInstance ? '' : (instance?.id ?? '');
  const {
    data: instanceModels,
    loading: instanceModelsLoading,
    isSuccess: instanceModelsSucceeded,
  } = useFetchInstanceModels(providerID, instanceID);

  useLayoutEffect(() => {
    if (
      !isDraftInstance &&
      (instanceModelsLoading || !instanceModelsSucceeded)
    ) {
      onInstanceModelsStatusChange?.(false);
    }
  }, [
    instanceModelsLoading,
    instanceModelsSucceeded,
    isDraftInstance,
    onInstanceModelsStatusChange,
  ]);

  // 3a. Draft-only: locally-tracked "added models" list.
  // The backend has no per-instance models yet, so per-model add /
  // remove / batch-toggle on a draft mutates this array instead of
  // firing a mutation. The host save handler then flushes the latest
  // snapshot through `model_info` on save. Reset when the provider
  // or instance changes (rare in practice since the host remounts
  // the section on draft switch, but kept as a safety net).
  const [draftModels, setDraftModels] = useState<IProviderModelItem[]>([]);
  // Names of catalog models the user has manually removed for this draft.
  // Every catalog fetch (mount auto-fetch and "List models" clicks)
  // auto-adds incoming models EXCEPT the names in this set, so removed
  // models stay removed while newly listed models are added by default.
  const removedDraftModelsRef = useRef<Set<string>>(new Set());
  // Names any listing has returned for this draft, and names the user typed in
  // as custom models. A live listing drops the draft models it no longer
  // returns (e.g. after the region changed), except the custom ones.
  const listedDraftModelsRef = useRef<Set<string>>(new Set());
  const customDraftModelsRef = useRef<Set<string>>(new Set());
  useEffect(() => {
    setDraftModels([]);
    removedDraftModelsRef.current = new Set();
    listedDraftModelsRef.current = new Set();
    customDraftModelsRef.current = new Set();
  }, [providerName, instanceName]);

  // Merge a freshly fetched catalog batch into the draft list, skipping
  // already-added models and ones the user has previously removed. Only a live
  // listing drops models: the bundled catalog, which the backend also returns
  // when a live fetch fails, says nothing about availability.
  const mergeCatalogIntoDraft = useCallback(
    (items: IProviderModelItem[], isLive: boolean) => {
      const removed = removedDraftModelsRef.current;
      const listed = new Set(items.map((m) => modelNameKey(m.name)));
      const unavailable = new Set(
        isLive
          ? [...listedDraftModelsRef.current].filter(
              (key) =>
                !listed.has(key) && !customDraftModelsRef.current.has(key),
            )
          : [],
      );
      listed.forEach((key) => listedDraftModelsRef.current.add(key));
      setDraftModels((prev) => {
        const kept = prev.filter((m) => !unavailable.has(modelNameKey(m.name)));
        const existing = new Set(kept.map((m) => modelNameKey(m.name)));
        const incoming = items.filter(
          (m) =>
            !existing.has(modelNameKey(m.name)) &&
            !removed.has(modelNameKey(m.name)),
        );
        return incoming.length === 0 && kept.length === prev.length
          ? prev
          : [...kept, ...incoming];
      });
    },
    [],
  );

  // 3. Upstream catalog + auto-fetch on mount.
  const {
    catalog,
    setCatalog,
    updateCatalogModel,
    clearCatalogOverride,
    manualListLoading,
    hasFetched,
    handleListModels,
  } = useModelsCatalog({
    providerName,
    instanceName,
    hideActions,
    resolveCreds,
    instanceModels,
    instance,
    apiKeyValue: currentCreds.apiKey,
    baseUrlValue: currentCreds.baseUrl,
    regionValue: currentCreds.region,
    instanceDetailsLoaded,
    onCatalogFetched: isDraftInstance ? mergeCatalogIntoDraft : undefined,
  });

  const addDraftModel = useCallback((model: IProviderModelItem) => {
    removedDraftModelsRef.current.delete(modelNameKey(model.name));
    setDraftModels((prev) =>
      prev.some((m) => modelNameKey(m.name) === modelNameKey(model.name))
        ? prev
        : [...prev, model],
    );
  }, []);
  const removeDraftModel = useCallback((name: string) => {
    removedDraftModelsRef.current.add(modelNameKey(name));
    customDraftModelsRef.current.delete(modelNameKey(name));
    setDraftModels((prev) =>
      prev.filter((m) => modelNameKey(m.name) !== modelNameKey(name)),
    );
  }, []);
  const updateDraftModel = useCallback((item: IProviderModelItem) => {
    setDraftModels((prev) =>
      prev.map((m) =>
        modelNameKey(m.name) === modelNameKey(item.name)
          ? { ...m, ...item }
          : m,
      ),
    );
  }, []);
  // Batch toggle replaces the whole list. Diff the next list against the
  // current one so batch-removed names stay excluded from future catalog
  // merges and batch-added names are eligible again.
  const applyDraftModelsList = useCallback((next: IProviderModelItem[]) => {
    const removed = removedDraftModelsRef.current;
    setDraftModels((prev) => {
      const nextNames = new Set(next.map((m) => modelNameKey(m.name)));
      prev.forEach((m) => {
        if (!nextNames.has(modelNameKey(m.name))) {
          removed.add(modelNameKey(m.name));
          customDraftModelsRef.current.delete(modelNameKey(m.name));
        }
      });
      next.forEach((m) => removed.delete(modelNameKey(m.name)));
      return next;
    });
  }, []);

  // 4. Derived union list (instance ∪ catalog) + push to host.
  const { instanceItems, models, isModelAdded } = useModelsDerived({
    catalog,
    instanceModels,
    instanceModelsLoading,
    instanceModelsSucceeded,
    draftModels,
    isDraftInstance,
    onInstanceModelsChange,
    onInstanceModelsEdited,
  });

  useEffect(() => {
    if (!isDraftInstance && !instanceModelsLoading && instanceModelsSucceeded) {
      onInstanceModelsStatusChange?.(true);
    }
  }, [
    instanceModelsLoading,
    instanceModelsSucceeded,
    isDraftInstance,
    onInstanceModelsStatusChange,
  ]);

  // 5. Search + tag filter.
  const { search, tag, setSearch, setTag, filteredModels, allTags } =
    useModelsFilter(models);

  // 6. Per-model verify state + batch verify.
  const { verify, handleVerify, batchVerifying, handleBatchVerify } =
    useModelVerify({
      providerName,
      resolveCreds,
      instanceModels,
      instance,
      getFormValues,
      verifyTransform,
    });

  const handleBatchVerifyClick = useCallback(() => {
    handleBatchVerify(filteredModels);
  }, [filteredModels, handleBatchVerify]);

  // 7. Add / remove / batch toggle / custom add.
  const {
    allFilteredAdded,
    handleAddModel,
    handleRemoveModel,
    handleAddCustom,
    handleBatchToggleModels,
    batchLoading,
  } = useModelMutations({
    providerName,
    providerID,
    instanceName,
    instanceID,
    isDraftInstance,
    hideActions,
    resolveCreds,
    instance,
    instanceItems,
    filteredModels,
    isModelAdded,
    setCatalog,
    clearCatalogOverride,
    addDraftModel,
    removeDraftModel,
    setDraftModelsList: applyDraftModelsList,
  });

  // 8. Edit dialog state + submit.
  const {
    editingModel,
    setEditingModel,
    editModelDialogFields,
    editDefaultValues,
    handleEditSubmit,
    editLoading,
    customModelDialogFields,
    providerFeatureKeys,
  } = useModelEdit({
    providerName,
    providerID,
    instanceName,
    instanceID,
    isModelAdded,
    isDraftInstance,
    defaultToolsEnabled: isDraftInstance,
    updateCatalogModel,
    clearCatalogOverride,
    updateDraftModel,
  });

  // Add-custom-model dialog open state (local UI state).
  const [dialogOpen, setDialogOpen] = useState(false);
  const handleAddCustomClick = useCallback(() => {
    setDialogOpen(true);
  }, []);

  // Mirror dialog open state up to the host so it can pause its
  // blur-driven auto-save while the dialog is open (focus shifts into a
  // React Portal outside the host's onBlurCapture container).
  useEffect(() => {
    const open = dialogOpen || editingModel !== null;
    onBlurSuppressChange?.(open);
    return () => {
      if (open) onBlurSuppressChange?.(false);
    };
  }, [dialogOpen, editingModel, onBlurSuppressChange]);

  // hideIfEmpty: render nothing once the first fetch completes with no models.
  if (hideIfEmpty && hasFetched && models.length === 0) {
    return null;
  }

  return (
    <div className="flex flex-col gap-3" data-testid="models-section">
      <div className="flex items-center justify-between gap-2">
        <div className="text-sm font-medium text-text-primary">
          {t('setting.models')}
        </div>
        {!hideActions && (
          <div className="flex items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              onClick={handleListModels}
              disabled={manualListLoading}
              data-testid="models-list-button"
            >
              {manualListLoading && <Loader2 className="size-3 animate-spin" />}
              {t('setting.listModels')}
            </Button>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  variant="outline"
                  size="icon-sm"
                  aria-label={tSetting('moreActions')}
                  data-testid="models-more-actions"
                >
                  <MoreHorizontal className="size-4" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-48">
                <DropdownMenuItem
                  justifyBetween={false}
                  onClick={handleAddCustomClick}
                  data-testid="models-add-custom"
                >
                  <Plus className="size-4" />
                  {tSetting('addCustomModel')}
                </DropdownMenuItem>
                <DropdownMenuItem
                  justifyBetween={false}
                  onClick={handleBatchVerifyClick}
                  disabled={batchVerifying || filteredModels.length === 0}
                  data-testid="models-batch-verify"
                >
                  {batchVerifying ? (
                    <Loader2 className="size-4 animate-spin" />
                  ) : (
                    <ShieldCheck className="size-4" />
                  )}
                  {tSetting('batchVerifyModels')}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        )}
      </div>

      <div className="flex flex-col gap-2 bg-bg-card rounded-sm p-5">
        <div className="flex flex-col gap-2 ">
          <div className="flex items-center gap-2">
            <SearchInput
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder={t('setting.search')}
              rootClassName="flex-1"
            />
            {!hideActions && (
              // When every filtered model is already added the toggle
              // switches to "remove all" mode: the click opens a
              // confirmation dialog instead of mutating directly, so the
              // button acts as the dialog trigger and the handler moves
              // to `onOk`.
              <ConfirmDeleteDialog
                hidden={!allFilteredAdded}
                onOk={handleBatchToggleModels}
                title={t('common.removeThem')}
                okButtonText={t('common.remove')}
              >
                <Button
                  variant="outline"
                  size="icon-sm"
                  onClick={
                    allFilteredAdded ? undefined : handleBatchToggleModels
                  }
                  disabled={batchLoading || filteredModels.length === 0}
                  aria-label={
                    allFilteredAdded
                      ? tSetting('batchRemoveModels')
                      : tSetting('batchAddModels')
                  }
                  title={
                    allFilteredAdded
                      ? tSetting('batchRemoveModels')
                      : tSetting('batchAddModels')
                  }
                  data-testid="models-batch-toggle"
                >
                  {batchLoading ? (
                    <Loader2 className="size-4 animate-spin" />
                  ) : allFilteredAdded ? (
                    <ListMinus className="size-4" />
                  ) : (
                    <ListPlus className="size-4" />
                  )}
                </Button>
              </ConfirmDeleteDialog>
            )}
          </div>
          <div className="flex flex-wrap gap-1.5">
            <TagFilterButton
              label={tSetting('allModels')}
              count={models.length}
              active={tag === null}
              onClick={() => setTag(null)}
            />
            {allTags.map((tKey) => (
              <TagFilterButton
                key={tKey}
                label={mapModelKey[tKey as keyof typeof mapModelKey] || tKey}
                count={
                  models.filter((m) => m.model_types?.includes(tKey)).length
                }
                active={tag === tKey}
                onClick={() => setTag(tag === tKey ? null : tKey)}
              />
            ))}
          </div>
        </div>

        <div className="rounded-lg max-h-80 overflow-auto scrollbar-auto ">
          {filteredModels.length === 0 ? (
            <div className="flex items-center justify-center text-text-secondary text-sm py-6 gap-2">
              <Search className="size-4" />
              {t('setting.listModelsEmpty')}
            </div>
          ) : (
            <ul>
              {filteredModels.map((model) => (
                <ModelRow
                  key={model.name}
                  model={model}
                  isAdded={isModelAdded(model.name)}
                  verifyStatus={verify[model.name] ?? 'idle'}
                  hideActions={hideActions}
                  onVerify={() => handleVerify(model)}
                  onAdd={() => handleAddModel(model)}
                  onRemove={() => handleRemoveModel(model)}
                  onEdit={() => setEditingModel(model)}
                  editLabel={tSetting('editModel')}
                />
              ))}
            </ul>
          )}
        </div>
      </div>

      <AddCustomModelDialog
        open={dialogOpen}
        onOpenChange={setDialogOpen}
        title={tSetting('addCustomModelTitle')}
        fields={customModelDialogFields}
        existingNames={models.map((m) => m.name)}
        providerFeatureKeys={providerFeatureKeys}
        onSubmit={async (item) => {
          customDraftModelsRef.current.add(modelNameKey(item.name));
          await handleAddCustom(item);
          setDialogOpen(false);
        }}
        submitText={tc('confirm')}
        cancelText={tc('cancel')}
      />

      <AddCustomModelDialog
        open={editingModel !== null}
        onOpenChange={(open) => {
          if (!open) setEditingModel(null);
        }}
        title={tSetting('editModel')}
        fields={editModelDialogFields}
        existingNames={models
          .filter(
            (m) =>
              editingModel === null ||
              modelNameKey(m.name) !== modelNameKey(editingModel.name),
          )
          .map((m) => m.name)}
        providerFeatureKeys={providerFeatureKeys}
        defaultValues={editDefaultValues}
        loading={editLoading}
        onSubmit={async (item) => {
          await handleEditSubmit(item);
        }}
        submitText={tc('confirm')}
        cancelText={tc('cancel')}
      />
    </div>
  );
}

export default ModelsSection;
