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

import { IProviderModelItem } from '@/interfaces/request/llm';
import { modelNameKey } from '@/utils/llm-util';
import { useCallback, useEffect, useRef, useState } from 'react';
import { mergeDraftCatalog } from './hooks';

/**
 * The models added to a draft (unsaved) instance. The backend has no
 * per-instance models yet, so per-model add / remove / batch-toggle on a draft
 * mutates this list instead of firing a mutation. The host save handler then
 * flushes the latest snapshot through `model_info` on save. Reset when the
 * provider or instance changes (rare in practice since the host remounts the
 * section on draft switch, but kept as a safety net).
 */
export function useDraftModels(providerName: string, instanceName: string) {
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

  // Merge a freshly fetched catalog batch into the draft list (see
  // mergeDraftCatalog). Only a live listing drops models: the bundled catalog,
  // which the backend also returns when a live fetch fails, says nothing about
  // availability.
  const mergeCatalogIntoDraft = useCallback(
    (
      items: IProviderModelItem[],
      connectionChanged: boolean,
      isLive: boolean,
    ) => {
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
      setDraftModels((prev) =>
        mergeDraftCatalog(
          prev.filter((m) => !unavailable.has(modelNameKey(m.name))),
          items,
          removedDraftModelsRef.current,
          connectionChanged,
        ),
      );
    },
    [],
  );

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
  const markCustomDraftModel = useCallback((name: string) => {
    customDraftModelsRef.current.add(modelNameKey(name));
  }, []);

  return {
    draftModels,
    mergeCatalogIntoDraft,
    addDraftModel,
    markCustomDraftModel,
    removeDraftModel,
    updateDraftModel,
    applyDraftModelsList,
  };
}
