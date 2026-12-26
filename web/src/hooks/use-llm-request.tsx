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

import message from '@/components/ui/message';
import { LLMFactory, ModelTypeToField } from '@/constants/llm';
import { useAdditionalModelValidIds } from '@/ee/hooks/use-additional-model-valid-ids';
import {
  IAddedModel,
  IAvailableProvider,
  IDefaultModel,
  IInstanceModel,
  IMyLlmValue,
  IProviderInstance,
} from '@/interfaces/database/llm';
import {
  IAddInstanceModelRequestBody,
  IAddProviderInstanceRequestBody,
  IAddProviderRequestBody,
  IDeleteInstanceModelsRequestBody,
  IDeleteProviderInstanceRequestBody,
  IEditInstanceModelRequestBody,
  IListAllModelsRequestParams,
  IListProviderModelsRequestBody,
  IListProvidersRequestParams,
  IModelInfo,
  IPatchInstanceModelRequestBody,
  ISetDefaultModelRequestBody,
  IUpdateModelStatusRequestBody,
  IUpdateProviderInstanceRequestBody,
} from '@/interfaces/request/llm';
import llmService from '@/services/llm-service';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { createContext, useContext, useMemo } from 'react';
import { useTranslation } from 'react-i18next';

import {
  buildValidModelIds,
  getDefaultModelIdByField,
  parseModelValue,
} from '@/utils/llm-util';
import { useWarnEmptyModel } from './use-warn-empty-model';

export const ModelResourceAccessUserIdContext = createContext<
  string | undefined | null
>(undefined);
export const ModelResourceTenantIdContext = createContext<string | undefined>(
  undefined,
);

export const enum LLMApiAction {
  AllModels = 'allModels',
  AvailableProviders = 'availableProviders',
  AddedProviders = 'addedProviders',
  AddProvider = 'addProvider',
  AddProviderInstance = 'addProviderInstance',
  VerifyProviderConnection = 'verifyProviderConnection',
  ListProviderModels = 'listProviderModels',
  AddInstanceModel = 'addInstanceModel',
  EditInstanceModel = 'editInstanceModel',
  DeleteProviderInstance = 'deleteProviderInstance',
  DeleteInstanceModels = 'deleteInstanceModels',
  UpdateProviderInstance = 'updateProviderInstance',
  PatchInstanceModel = 'patchInstanceModel',
  ListDefaultModels = 'listDefaultModels',
  SetDefaultModel = 'setDefaultModel',
}

export const LlmKeys = {
  availableProviders: () => [LLMApiAction.AvailableProviders] as const,
  addedProviders: () => [LLMApiAction.AddedProviders] as const,
  allModels: (modelType?: string) =>
    [LLMApiAction.AllModels, modelType] as const,
  allModelsByScope: (
    modelType?: string,
    resourceTenantId?: string,
    accessUserId?: string,
    ownerIDs?: string[],
  ) =>
    [
      ...LlmKeys.allModels(modelType),
      resourceTenantId,
      accessUserId,
      ownerIDs,
    ] as const,
  providerInstances: (providerID: string) =>
    [LLMApiAction.AddedProviders, providerID, 'instances'] as const,
  providerInstance: (providerID: string, id: string) =>
    [LLMApiAction.AddedProviders, providerID, id, 'instance'] as const,
  instanceModels: (providerID: string, instanceID: string) =>
    [LLMApiAction.AddedProviders, providerID, instanceID, 'models'] as const,
  defaultModels: () => [LLMApiAction.ListDefaultModels] as const,
};

export const useFetchAvailableProviders = () => {
  const { data, isFetching: loading } = useQuery<IAvailableProvider[]>({
    queryKey: LlmKeys.availableProviders(),
    initialData: [],
    gcTime: 0,
    queryFn: async () => {
      const params: IListProvidersRequestParams = { available: true };
      const { data } = await llmService.listProviders({ params }, true);

      return data?.data ?? [];
    },
  });

  return { data, loading };
};

export const useFetchAddedProviders = () => {
  const { data, isFetching: loading } = useQuery<IAvailableProvider[]>({
    queryKey: LlmKeys.addedProviders(),
    initialData: [],
    gcTime: 0,
    queryFn: async () => {
      const { data } = await llmService.listProviders({ params: {} }, true);

      return data?.data ?? [];
    },
  });

  return { data, loading };
};

export const useFetchAllAddedModels = (
  modelType?: string,
  resourceTenantId?: string,
  accessUserId?: string | null,
  ownerIDs?: string[],
) => {
  const contextTenantId = useContext(ModelResourceTenantIdContext);
  const contextAccessUserId = useContext(ModelResourceAccessUserIdContext);
  const modelResourceTenantId = resourceTenantId || contextTenantId;
  const waitingForAccessUser =
    accessUserId === null ||
    accessUserId === '' ||
    (accessUserId === undefined &&
      (contextAccessUserId === null || contextAccessUserId === ''));
  const modelAccessUserId =
    accessUserId === undefined
      ? (contextAccessUserId ?? undefined)
      : (accessUserId ?? undefined);
  const {
    data,
    isFetching: loading,
    refetch,
    isFetched,
    isError,
  } = useQuery<IAddedModel[]>({
    queryKey: LlmKeys.allModelsByScope(
      modelType,
      modelResourceTenantId,
      modelAccessUserId,
      ownerIDs,
    ),
    initialData: [],
    gcTime: 0,
    enabled: !waitingForAccessUser,
    queryFn: async () => {
      const params: IListAllModelsRequestParams = {};
      if (modelType) {
        params.type = modelType;
      }
      if (modelAccessUserId) {
        params.access_user_id = modelAccessUserId;
      }
      if (ownerIDs?.length) {
        params.owner_ids = ownerIDs;
      }
      const { data } = await llmService.listAllAddedModels(
        { params, paramsSerializer: { indexes: null } },
        true,
      );

      return data?.data ?? [];
    },
  });

  // `data` is seeded with `initialData: []`, so it can't tell a real empty
  // result apart from "fetch hasn't completed yet" — `isFetched` stays false
  // until a genuine response (or error) arrives.
  return { data, loading, isFetched, isError, refetch };
};

/**
 * The set of ids under which added models of the given types can be
 * referenced (both the model_id form and the legacy composite form), for
 * validating that a persisted form value still points at an existing model.
 * `isFetched` must be checked before trusting `validIds` — while the model
 * list is loading it is empty and every value would look missing.
 */
export const useModelValidIds = (
  modelTypes: string[],
  resourceTenantId?: string,
  accessUserId?: string | null,
  includeAdditionalValidIds = true,
) => {
  const contextTenantId = useContext(ModelResourceTenantIdContext);
  const contextAccessUserId = useContext(ModelResourceAccessUserIdContext);
  const waitingForAccessUser =
    accessUserId === null ||
    accessUserId === '' ||
    (accessUserId === undefined &&
      (contextAccessUserId === null || contextAccessUserId === ''));
  const { data, isFetched, refetch } = useFetchAllAddedModels(
    undefined,
    resourceTenantId,
    accessUserId,
  );
  const directValidIds = useMemo(
    () => buildValidModelIds(data, modelTypes),
    [data, modelTypes],
  );
  const {
    validIds: additionalValidIds,
    isSettled,
    getPendingMessage,
    resolveValidIds: resolveAdditionalValidIds,
  } = useAdditionalModelValidIds({
    modelTypes,
    models: data,
    modelsFetched: isFetched,
    enabled: includeAdditionalValidIds,
    ownerTenantId: resourceTenantId || contextTenantId,
  });
  const validIds = useMemo(
    () => new Set([...directValidIds, ...additionalValidIds]),
    [additionalValidIds, directValidIds],
  );

  const resolveValidIds = async () => {
    if (waitingForAccessUser) {
      throw new Error('Resource owner is not loaded');
    }
    const result = await refetch();
    if (result.isError) throw result.error;
    const freshModels = result.data ?? [];
    const freshAdditionalIds = await resolveAdditionalValidIds(freshModels);
    return new Set([
      ...buildValidModelIds(freshModels, modelTypes),
      ...freshAdditionalIds,
    ]);
  };

  return {
    validIds,
    isFetched,
    isSettled,
    getPendingMessage,
    resolveValidIds,
  };
};

export function useFindLlmByUuid(
  resourceTenantId?: string,
  accessUserId?: string | null,
) {
  const { data: models } = useFetchAllAddedModels(
    undefined,
    resourceTenantId,
    accessUserId,
  );

  return (uuid: string) => {
    const parsed = parseModelValue(uuid);
    if (parsed) {
      return models.find(
        (m) =>
          m.name === parsed.model_name &&
          m.instance_name === parsed.model_instance &&
          m.provider_name === parsed.model_provider,
      );
    }
    return undefined;
  };
}

export const useFetchProviderInstances = (providerName: string) => {
  const { data, isFetching: loading } = useQuery<IProviderInstance[]>({
    queryKey: LlmKeys.providerInstances(providerName),
    initialData: [],
    gcTime: 0,
    enabled: !!providerName,
    queryFn: async () => {
      const { data } = await llmService.listProviderInstances(
        { provider_name: providerName },
        true,
      );
      return data?.data ?? [];
    },
  });

  return { data, loading };
};

export const useFetchProviderInstance = (providerID: string, id: string) => {
  return useQuery<IProviderInstance>({
    queryKey: LlmKeys.providerInstance(providerID, id),
    initialData: undefined as unknown as IProviderInstance,
    gcTime: 0,
    enabled: false,
    queryFn: async () => {
      const { data } = await llmService.showProviderInstance(
        { provider_name: providerID, provider_id: providerID, id },
        true,
      );
      return (data?.data ?? {}) as IProviderInstance;
    },
  });
};

export const useFetchInstanceModels = (
  providerID: string,
  instanceID: string,
) => {
  const {
    data,
    isFetching: loading,
    isSuccess,
    isFetchedAfterMount,
  } = useQuery<IInstanceModel[]>({
    queryKey: LlmKeys.instanceModels(providerID, instanceID),
    initialData: [],
    gcTime: 0,
    enabled: !!providerID && !!instanceID && instanceID !== '__draft__',
    queryFn: async () => {
      const { data } = await llmService.listInstanceModels(
        {
          provider_name: providerID,
          instance_name: instanceID,
          provider_id: providerID,
          instance_id: instanceID,
        },
        true,
      );
      if (data?.code !== 0) {
        throw new Error(data?.message || 'Failed to fetch instance models');
      }
      return data?.data ?? [];
    },
  });

  return { data, loading, isSuccess, isFetchedAfterMount };
};

export type LlmItem = { name: string; logo: string } & IMyLlmValue;

export const useAddProvider = () => {
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [LLMApiAction.AddProvider],
    mutationFn: async (params: IAddProviderRequestBody) => {
      // Skip the add only when the caller already owns an instance under this
      // provider (that guarantees an owned provider row, so creating a sibling
      // instance resolves). We must NOT decide from `GET /providers`: in the
      // enterprise build that list also returns providers the caller can merely
      // read because another user shared their instance. Such a provider is
      // listed but has no row owned by the caller, so skipping the add there
      // makes `CreateProviderInstance` fail with
      // "provider '<name>' does not exist". Ownership is per-instance via
      // `is_owner`, so check the instance list instead.
      try {
        const { data: instanceRes } = await llmService.listProviderInstances(
          {
            provider_name: params.provider_name,
            // No readable instances / provider not added yet is an expected
            // miss here - don't surface a global error toast.
            skipGlobalErrorNotification: true,
          },
          true,
        );
        const instances: IProviderInstance[] = instanceRes?.data ?? [];
        if (instances.some((instance) => instance.is_owner === true)) {
          return { code: 0, data: null };
        }
      } catch {
        // Treat an unreadable/absent instance list as "not owned yet" and add.
      }
      const { data } = await llmService.addProvider(params);
      return data;
    },
  });

  return { data, loading, addProvider: mutateAsync };
};

export const useAddProviderInstance = () => {
  const { addProvider } = useAddProvider();
  const queryClient = useQueryClient();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [LLMApiAction.AddProviderInstance],
    mutationFn: async (
      params: IAddProviderInstanceRequestBody & { verify?: boolean },
    ) => {
      try {
        await addProvider({ provider_name: params.llm_factory });
      } catch {
        // ignore and proceed to add
      }

      // The provider is carried in the URL path
      // (`/providers/<llm_factory>/instances`), so `llm_factory` must not
      // be duplicated in the request body. Keep it only for URL building
      // (native-config form) and send the remaining fields as the body.
      const { llm_factory, ...body } = params;
      const { data } = await llmService.addProviderInstance(
        { llm_factory, data: body },
        true,
      );
      if (data.code === 0 && !params.verify) {
        // Invalidate `addedProviders` so `has_instance` flips to `true`
        // for providers that just gained their first instance. Without
        // this, the parent page keeps `providerQueryName === ''` (the
        // `has_instance` gate in index.tsx) and the `providerInstances`
        // query stays disabled, so the newly-saved instance never
        // appears. `exact: true` avoids cascading into every
        // providerInstances / instanceModels query (they share the
        // `['AddedProviders', ...]` prefix) - the dedicated invalidation
        // below handles those.
        queryClient.invalidateQueries({
          queryKey: LlmKeys.addedProviders(),
          exact: true,
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.providerInstances(params.llm_factory),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.allModels(),
        });
      }
      return data;
    },
  });

  return { data, loading, addProviderInstance: mutateAsync };
};

export const useVerifyProviderConnection = () => {
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [LLMApiAction.VerifyProviderConnection],
    mutationFn: async (params: {
      provider_name: string;
      api_key?: string | Record<string, any>;
      clear_api_key?: boolean;
      use_saved_credentials?: boolean;
      api_key_config?: Record<string, unknown>;
      base_url?: string;
      region?: string;
      model_info?: IModelInfo[];
      instance_id?: string;
    }) => {
      const { data } = await llmService.verifyProviderConnection(params);
      return data;
    },
  });

  return { data, loading, verifyProviderConnection: mutateAsync };
};

export const useListProviderModels = () => {
  const { isPending: loading, mutateAsync } = useMutation({
    mutationKey: [LLMApiAction.ListProviderModels],
    mutationFn: async (params: IListProviderModelsRequestBody) => {
      const {
        provider_name,
        api_key,
        base_url,
        region,
        use_saved_credentials,
        api_key_config,
        provider_id,
        instance_name,
        instance_id,
        skipGlobalErrorNotification,
      } = params;
      // Unsaved Google Cloud credentials hold a service account key: send
      // them in a POST body so the key never appears in a URL.
      if (
        !use_saved_credentials &&
        provider_name === LLMFactory.GoogleCloud &&
        api_key !== null &&
        typeof api_key === 'object'
      ) {
        const { data } = await llmService.listProviderModelsWithCredentials(
          {
            provider_name,
            data: {
              api_key,
              ...(base_url !== undefined ? { base_url } : {}),
              ...(region !== undefined ? { region } : {}),
            },
            ...(skipGlobalErrorNotification
              ? { skipGlobalErrorNotification }
              : {}),
          },
          true,
        );
        return data;
      }
      // GET /api/v1/providers/<provider_name>/models
      // The API accepts api_key and base_url as optional query parameters.
      // api_key is expected as a string; values in {} object form must be
      // JSON-stringified before being sent.
      const queryParams: Record<string, string> = {};
      if (!use_saved_credentials && api_key !== undefined) {
        queryParams.api_key =
          typeof api_key === 'string' ? api_key : JSON.stringify(api_key);
      }
      if (base_url !== undefined) {
        queryParams.base_url = base_url;
      }
      if (region !== undefined) {
        queryParams.region = region;
      }
      if (use_saved_credentials) {
        queryParams.use_saved_credentials = 'true';
        if (provider_id) queryParams.provider_id = provider_id;
        if (instance_id) queryParams.instance_id = instance_id;
        if (api_key_config !== undefined) {
          queryParams.api_key_config = JSON.stringify(api_key_config);
        }
      }
      // Identifies the saved instance used for credentials and fallback
      // configuration when the form does not supply a value.
      if (instance_name) {
        queryParams.instance_name = instance_name;
      }
      const { data } = await llmService.listProviderModels(
        {
          provider_name,
          params: queryParams,
          ...(skipGlobalErrorNotification
            ? { skipGlobalErrorNotification }
            : {}),
        },
        true,
      );
      return data;
    },
  });

  return { loading, listProviderModels: mutateAsync };
};

export const useAddInstanceModel = () => {
  const queryClient = useQueryClient();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [LLMApiAction.AddInstanceModel],
    mutationFn: async (
      params: {
        provider_name: string;
        instance_name: string;
        provider_id?: string;
        instance_id?: string;
      } & IAddInstanceModelRequestBody,
    ) => {
      const { data } = await llmService.addInstanceModel(params);
      if (data.code === 0) {
        // `exact: true` keeps the invalidation to the provider summary
        // list. Without it the [AddedProviders] prefix would also match
        // every providerInstances / instanceModels query and refetch
        // every provider's instances — we only want the current one.
        queryClient.invalidateQueries({
          queryKey: LlmKeys.addedProviders(),
          exact: true,
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.allModels(),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.instanceModels(
            params.provider_id ?? params.provider_name,
            params.instance_id ?? params.instance_name,
          ),
        });
      }
      return data;
    },
  });

  return { data, loading, addInstanceModel: mutateAsync };
};

export const useEditInstanceModel = () => {
  const queryClient = useQueryClient();
  const { t } = useTranslation();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [LLMApiAction.EditInstanceModel],
    mutationFn: async (
      params: {
        provider_name: string;
        instance_name: string;
        provider_id?: string;
        instance_id?: string;
      } & IEditInstanceModelRequestBody,
    ) => {
      const { data } = await llmService.editInstanceModel(params);
      if (data.code === 0) {
        message.success(t('message.modified'));
        queryClient.invalidateQueries({
          queryKey: LlmKeys.instanceModels(
            params.provider_id ?? params.provider_name,
            params.instance_id ?? params.instance_name,
          ),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.allModels(),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.defaultModels(),
        });
      }
      return data;
    },
  });

  return { data, loading, editInstanceModel: mutateAsync };
};

export const useDeleteProviderInstance = () => {
  const queryClient = useQueryClient();
  const { t } = useTranslation();
  const {
    data,
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: [LLMApiAction.DeleteProviderInstance],
    mutationFn: async (params: IDeleteProviderInstanceRequestBody) => {
      const { data } = await llmService.deleteProviderInstance(params);
      if (data.code === 0) {
        queryClient.invalidateQueries({
          queryKey: LlmKeys.addedProviders(),
          exact: true,
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.providerInstances(params.provider_name),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.allModels(),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.defaultModels(),
        });

        message.success(t('message.deleted'));
      }
      return data;
    },
  });

  return { data, loading, deleteProviderInstance: mutateAsync };
};

export const useUpdateModelStatus = () => {
  const queryClient = useQueryClient();
  const { t } = useTranslation();
  const { isPending: loading, mutateAsync } = useMutation({
    mutationKey: [LLMApiAction.AddedProviders, 'updateModelStatus'],
    mutationFn: async (params: IUpdateModelStatusRequestBody) => {
      const { data } = await llmService.updateModelStatus(params);
      if (data.code === 0) {
        message.success(t('message.modified'));
        queryClient.invalidateQueries({
          queryKey: LlmKeys.defaultModels(),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.instanceModels(
            params.provider_id ?? params.provider_name,
            params.instance_id ?? params.instance_name,
          ),
        });
      }
      return data;
    },
  });

  return { loading, updateModelStatus: mutateAsync };
};

/**
 * PATCH `/providers/{name}/instances/{name}/models/{model_name}` — updates
 * a single model's editable fields (max_tokens, model_type, status, is_tools).
 * Used by the per-row Edit dialog. Distinct from `useUpdateModelStatus`
 * (which only flips the active/inactive bit) so call sites can pass the
 * full set of editable fields without coercing them into the status hook.
 */
export const usePatchInstanceModel = () => {
  const queryClient = useQueryClient();
  const { t } = useTranslation();
  const { isPending: loading, mutateAsync } = useMutation({
    mutationKey: [LLMApiAction.PatchInstanceModel],
    mutationFn: async (params: IPatchInstanceModelRequestBody) => {
      const { data } = await llmService.patchInstanceModel(params);
      if (data.code === 0) {
        message.success(t('message.modified'));
        queryClient.invalidateQueries({
          queryKey: LlmKeys.addedProviders(),
          exact: true,
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.instanceModels(
            params.provider_id ?? params.provider_name,
            params.instance_id ?? params.instance_name,
          ),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.allModels(),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.defaultModels(),
        });
      }
      return data;
    },
  });

  return { loading, patchInstanceModel: mutateAsync };
};

export const useDeleteInstanceModels = () => {
  const queryClient = useQueryClient();
  const { t } = useTranslation();
  const { isPending: loading, mutateAsync } = useMutation({
    mutationKey: [LLMApiAction.DeleteInstanceModels],
    mutationFn: async (params: IDeleteInstanceModelsRequestBody) => {
      const { data } = await llmService.deleteInstanceModels(params);
      if (data.code === 0) {
        message.success(t('message.deleted'));
        queryClient.invalidateQueries({
          queryKey: LlmKeys.addedProviders(),
          exact: true,
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.allModels(),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.defaultModels(),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.instanceModels(
            params.provider_id ?? params.provider_name,
            params.instance_id ?? params.instance_name,
          ),
        });
      }
      return data;
    },
  });

  return { loading, deleteInstanceModels: mutateAsync };
};

export const useUpdateProviderInstance = () => {
  const queryClient = useQueryClient();
  const { isPending: loading, mutateAsync } = useMutation({
    mutationKey: [LLMApiAction.UpdateProviderInstance],
    mutationFn: async (params: IUpdateProviderInstanceRequestBody) => {
      const { data } = await llmService.updateProviderInstance(params);
      if (data.code === 0) {
        queryClient.invalidateQueries({
          queryKey: LlmKeys.addedProviders(),
          exact: true,
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.providerInstances(params.provider_name),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.providerInstance(
            params.provider_id ?? params.provider_name,
            params.id,
          ),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.instanceModels(
            params.provider_id ?? params.provider_name,
            params.instance_id ?? params.instance_name,
          ),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.allModels(),
        });
        queryClient.invalidateQueries({
          queryKey: LlmKeys.defaultModels(),
        });
      }
      return data;
    },
  });

  return { loading, updateProviderInstance: mutateAsync };
};

export const useFetchDefaultModels = () => {
  const { data, isFetching: loading } = useQuery<IDefaultModel[]>({
    queryKey: LlmKeys.defaultModels(),
    // Tenant default models change rarely, and every mutation that can change
    // them invalidates this key explicitly, so hold the result for a while
    // instead of refetching per observer — there is one per dataset row.
    staleTime: 5 * 60 * 1000,
    initialData: [],
    // `initialData` alone would be timestamped as of now and so counted fresh
    // for the whole stale window, meaning the seeded empty list would never be
    // replaced by a real fetch. Backdate it so the first mount still fetches.
    initialDataUpdatedAt: 0,
    queryFn: async () => {
      const { data } = await llmService.listDefaultModels({}, true);
      return data?.data?.models ?? [];
    },
  });

  return { data, loading };
};

export const useFetchDefaultModelDictionary = (showEmptyModelWarn = false) => {
  const { data: defaultModels, loading } = useFetchDefaultModels();

  const result = useMemo(() => {
    const dict: Record<string, string> = {};
    Object.values(ModelTypeToField).forEach((field) => {
      dict[field] = getDefaultModelIdByField(defaultModels, field);
    });
    return dict;
  }, [defaultModels]);

  useWarnEmptyModel(showEmptyModelWarn, result.embd_id, result.llm_id, loading);

  return result;
};

export const useSetDefaultModel = () => {
  const queryClient = useQueryClient();
  const { t } = useTranslation();

  const { isPending: loading, mutateAsync } = useMutation({
    mutationKey: [LLMApiAction.SetDefaultModel],
    mutationFn: async (params: ISetDefaultModelRequestBody) => {
      const { data } = await llmService.setDefaultModel(params);
      if (data.code === 0) {
        message.success(t('message.modified'));
        queryClient.invalidateQueries({
          queryKey: LlmKeys.defaultModels(),
        });
      }
      return data;
    },
  });

  return { loading, setDefaultModel: mutateAsync };
};

/*
 * Enterprise modifications - keep on sync from open-source ragflow.
 * - useAddProvider: decides whether to add the provider from the provider's
 *   instance list (`is_owner`) instead of `GET /providers`. The enterprise
 *   build lists providers that are only shared by another user, so the old
 *   "isProviderAdded" short-circuit skipped the add for a provider the caller
 *   did not own, leaving no owned provider row and making sibling-instance
 *   creation fail with "provider '<name>' does not exist". This could not live
 *   in an ee overlay because the short-circuit is inside the OSS hook.
 */
