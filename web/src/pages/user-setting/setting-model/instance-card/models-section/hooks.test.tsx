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

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { useRef } from 'react';

import { modelNameKey } from '@/utils/llm-util';
import { SAVED_CREDENTIAL_MASK, useInstanceSaveState } from '../hooks';
import {
  applyDraftEdit,
  buildModelInfo,
  mergeDraftCatalog,
  selectDraftModel,
  DRAFT_INSTANCE_SENTINEL,
  useModelMutations,
  useModelsCatalog,
  useModelsDerived,
  useModelEdit,
  useModelVerify,
  useResolveCreds,
} from './hooks';

describe('buildModelInfo', () => {
  const model = { name: 'model', model_types: ['chat'], max_tokens: 0 };

  it.each([
    { features: [], draft: false, saved: false },
    { features: null, draft: true, saved: false },
    { features: ['is_tools'], draft: true, saved: true },
    { features: ['vision'], draft: false, saved: false },
  ])('resolves tools for features=$features', ({ features, draft, saved }) => {
    const items = [{ ...model, features }];
    expect(buildModelInfo(items, true)[0].extra?.is_tools).toBe(draft);
    expect(buildModelInfo(items)[0].extra?.is_tools).toBe(saved);
  });

  it('uses an explicit no-tools response even when a draft previously supported tools', () => {
    const onInstanceModelsChange = jest.fn();
    renderHook(() =>
      useModelsDerived({
        catalog: [{ ...model, features: [] }],
        instanceModels: undefined,
        instanceModelsLoading: false,
        instanceModelsSucceeded: false,
        draftModels: [{ ...model, features: ['is_tools'] }],
        isDraftInstance: true,
        onInstanceModelsChange,
      }),
    );
    expect(onInstanceModelsChange).toHaveBeenCalledWith([
      expect.objectContaining({ extra: { is_tools: false } }),
    ]);
  });

  it('preserves explicit user changes over provider declarations', () => {
    const items = [
      { ...model, features: [], extra: { is_tools: true } },
      { ...model, features: ['tools'], extra: { is_tools: false } },
    ];
    expect(buildModelInfo(items, true).map((m) => m.extra?.is_tools)).toEqual([
      true,
      false,
    ]);
  });
});

const mockListProviderModels = jest.fn();
const mockUpdateProviderInstance = jest.fn();
const mockVerifyProviderConnection = jest.fn();
const mockPatchInstanceModel = jest.fn();
function mockInstanceModelsKey(providerName: string, instanceName: string) {
  return ['addedProviders', providerName, instanceName, 'models'];
}

jest.mock('@/hooks/use-llm-request', () => ({
  LlmKeys: { instanceModels: mockInstanceModelsKey },
  useAddInstanceModel: () => ({ addInstanceModel: jest.fn() }),
  useDeleteInstanceModels: () => ({ deleteInstanceModels: jest.fn() }),
  useListProviderModels: () => ({
    listProviderModels: mockListProviderModels,
  }),
  usePatchInstanceModel: () => ({
    patchInstanceModel: mockPatchInstanceModel,
    loading: false,
  }),
  useUpdateProviderInstance: () => ({
    updateProviderInstance: mockUpdateProviderInstance,
    loading: false,
  }),
  useVerifyProviderConnection: () => ({
    verifyProviderConnection: mockVerifyProviderConnection,
  }),
}));

// The module chain under test (instance-card/hooks -> provider-schema field
// configs) reads `FormFieldType` at import time, so the stub must expose it.
jest.mock('@/components/dynamic-form', () => ({
  FormFieldType: new Proxy({}, { get: (_t, key) => String(key) }),
}));

jest.mock('../../provider-schema/hooks', () => ({
  useProviderFields: jest.fn(),
}));

jest.mock('../use-custom-model-fields', () => ({
  useCustomModelFields: () => [],
}));

jest.mock('@/services/llm-service', () => ({
  __esModule: true,
  default: { verifyProviderConnection: jest.fn() },
}));

jest.mock('../available-models', () => ({
  sortModelTypes: (types: string[]) => types,
}));

describe('draft connection changes', () => {
  it.each(['BeatAPI', 'airub'])(
    'drops stale declarations for %s but preserves edits and removals',
    async (providerName) => {
      const model = {
        name: 'gpt-review-new',
        model_types: ['chat'],
        max_tokens: 1,
      };
      const old = { ...model, features: [] };
      const edited = { ...old, name: 'edited', extra: { is_tools: false } };
      const removed = new Set(['removed']);
      let draft = mergeDraftCatalog([], [old, edited], removed, false);
      let apiKey = 'first';
      mockListProviderModels
        .mockReset()
        .mockResolvedValueOnce({ code: 0, data: [old] })
        .mockResolvedValueOnce({ code: 0, data: [model] })
        .mockResolvedValueOnce({
          code: 0,
          data: [model, { ...model, name: 'removed' }],
        });
      const { result } = renderHook(() =>
        useModelsCatalog({
          providerName,
          instanceName: DRAFT_INSTANCE_SENTINEL,
          hideActions: true,
          resolveCreds: () => ({ apiKey, baseUrl: undefined }),
          instanceModels: undefined,
          apiKeyValue: apiKey,
          baseUrlValue: undefined,
          onCatalogFetched: (items, changed) => {
            draft = mergeDraftCatalog(draft, items, removed, changed);
          },
        }),
      );
      const refresh = async () => {
        await act(async () => result.current.handleListModels());
        return buildModelInfo(draft, true).map((item) => item.extra?.is_tools);
      };
      expect(await refresh()).toEqual([false, false]);
      expect(await refresh()).toEqual([false, false]);
      apiKey = 'second';
      expect(await refresh()).toEqual([true, false]);
    },
  );
});

describe('FunASR draft discovery', () => {
  type DraftModel = import('@/interfaces/request/llm').IProviderModelItem;
  const model = (name: string): DraftModel => ({
    name,
    max_tokens: 0,
    model_types: ['asr'],
    features: null,
  });
  const bundled = [model('SenseVoiceSmall'), model('Fun-ASR-MLT-Nano')];
  const fallback = bundled.map((m) => ({ ...m, catalog_fallback: true }));
  const live = [model('sensevoice'), model('fun-asr-mlt-nano')];

  it.each([
    { url: 'http://wrong.test/v1', initial: fallback },
    { url: 'http://server.test/v1', initial: fallback },
    { url: '', initial: bundled },
  ])(
    'saves the exact server IDs after listing at "$url"',
    async ({ url, initial }) => {
      let baseUrl = url;
      let draft: DraftModel[] = [];
      const providerName = 'FunASR';
      mockListProviderModels
        .mockReset()
        .mockResolvedValueOnce({ code: 0, data: initial })
        .mockResolvedValueOnce({ code: 0, data: live });
      const { result } = renderHook(() =>
        useModelsCatalog({
          providerName,
          instanceName: DRAFT_INSTANCE_SENTINEL,
          hideActions: true,
          resolveCreds: () => ({ apiKey: '', baseUrl }),
          instanceModels: undefined,
          apiKeyValue: '',
          baseUrlValue: baseUrl,
          onCatalogFetched: (items, changed) => {
            draft = mergeDraftCatalog(
              draft,
              items,
              new Set(),
              changed,
              providerName,
            );
          },
        }),
      );
      const refresh = async () => {
        await act(async () => result.current.handleListModels());
        return buildModelInfo(draft, true).map((m) => m.model_name);
      };
      expect(await refresh()).toEqual(['SenseVoiceSmall', 'Fun-ASR-MLT-Nano']);
      baseUrl = 'http://server.test/v1';
      expect(await refresh()).toEqual(['sensevoice', 'fun-asr-mlt-nano']);
    },
  );

  it.each([true, false])(
    'preserves draft membership when discovery finishes during editing (added=%s)',
    async (added) => {
      const client = new QueryClient();
      const wrapper = ({ children }: { children: React.ReactNode }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      );
      const updateCatalogModel = jest.fn();
      let draft: DraftModel[] = added ? [...fallback] : [];
      const { result, rerender } = renderHook(
        () => {
          const { isModelAdded } = useModelsDerived({
            catalog: [],
            instanceModels: undefined,
            instanceModelsLoading: false,
            instanceModelsSucceeded: false,
            onInstanceModelsChange: jest.fn(),
            draftModels: draft,
            isDraftInstance: true,
          });
          return useModelEdit({
            providerName: 'FunASR',
            instanceName: DRAFT_INSTANCE_SENTINEL,
            isDraftInstance: true,
            isModelAdded,
            updateCatalogModel,
            clearCatalogOverride: jest.fn(),
            updateDraftModel: (item) => {
              draft = applyDraftEdit('FunASR', draft, item);
            },
          });
        },
        { wrapper },
      );
      act(() => result.current.setEditingModel(bundled[0]));
      draft = mergeDraftCatalog(draft, live, new Set(), true, 'FunASR');
      rerender();
      const edit = { ...bundled[0], max_tokens: 1024 };
      await act(async () => result.current.handleEditSubmit(edit));
      const refreshed = mergeDraftCatalog(
        draft,
        live,
        new Set(),
        false,
        'FunASR',
      );
      const saved = buildModelInfo(refreshed, true).filter(
        (m) => m.model_name === edit.name,
      );
      expect(updateCatalogModel).toHaveBeenCalledTimes(added ? 0 : 1);
      expect(saved).toEqual(
        added ? [expect.objectContaining({ max_tokens: 1024 })] : [],
      );
    },
  );

  it.each([true, false])(
    'keeps the exact FunASR server ID when editing a fallback (list first=%s)',
    (listFirst) => {
      const refresh = (draft: DraftModel[]) =>
        mergeDraftCatalog(draft, live, new Set(), false, 'FunASR');
      const edited = applyDraftEdit(
        'FunASR',
        listFirst ? refresh(fallback) : fallback,
        {
          ...bundled[1],
          max_tokens: 1024,
        },
      );
      const saved = listFirst ? edited : refresh(edited);
      for (const rows of [saved, refresh(saved)]) {
        expect(buildModelInfo(rows, true)).toEqual(
          expect.arrayContaining([
            expect.objectContaining({
              model_name: 'fun-asr-mlt-nano',
              max_tokens: 1024,
            }),
          ]),
        );
        expect(rows).toHaveLength(live.length);
      }
    },
  );

  it('does not rename manual models or guess between distinct server IDs', () => {
    const manual = bundled[1];
    const selected = selectDraftModel('FunASR', fallback[1]);
    const variants = [manual, live[1]];
    const refresh = (
      item: DraftModel,
      items: DraftModel[],
      provider = 'FunASR',
    ) => mergeDraftCatalog([item], items, new Set(), false, provider)[0];
    expect(refresh(manual, live)).toEqual(manual);
    expect(refresh(selected, variants)).toEqual(selected);
    expect(refresh(selected, live, 'OpenAI')).toEqual(selected);
    const edit = { ...live[1], max_tokens: 512 };
    expect(applyDraftEdit('FunASR', variants, edit)).toEqual([manual, edit]);
  });

  it('keeps explicit choices and skips removed models', () => {
    const edited = selectDraftModel('FunASR', {
      ...fallback[0],
      max_tokens: 1024,
    });
    const picked = selectDraftModel('FunASR', {
      ...model('manual'),
      catalog_fallback: true,
    });
    const draft = [edited, picked, model('custom'), fallback[1]];
    const next = mergeDraftCatalog(
      draft,
      live,
      new Set(['sensevoice']),
      true,
      'FunASR',
    );
    expect(next).toEqual([edited, picked, model('custom'), live[1]]);
  });

  it('keeps fallback rows on empty or failed listings and for other providers', () => {
    const refresh = (items: DraftModel[], provider = 'FunASR') =>
      mergeDraftCatalog(fallback, items, new Set(), false, provider);
    expect(refresh([])).toEqual(fallback);
    expect(refresh([fallback[0]])).toEqual(fallback);
    expect(refresh(live, 'OpenAI')).toEqual([...fallback, live[0]]);
  });
});

describe('BeatAPI draft refresh', () => {
  it('keeps live no-tools on failure, accepts recovery and resets on a new key', async () => {
    const model = { name: 'gpt-6-luna', model_types: ['chat'], max_tokens: 1 };
    const fallback = {
      code: 0,
      data: [{ ...model, features: ['is_tools'], catalog_fallback: true }],
    };
    const noTools = { code: 0, data: [{ ...model, features: [] }] };
    mockListProviderModels
      .mockReset()
      .mockResolvedValueOnce(fallback)
      .mockResolvedValueOnce(noTools)
      .mockResolvedValueOnce(fallback)
      .mockResolvedValueOnce({
        code: 0,
        data: [{ ...model, features: ['is_tools'] }],
      })
      .mockResolvedValueOnce(noTools)
      .mockResolvedValueOnce(fallback);
    let apiKey = 'first';
    const onCatalogFetched = jest.fn();
    const { result } = renderHook(() =>
      useModelsCatalog({
        providerName: 'BeatAPI',
        instanceName: DRAFT_INSTANCE_SENTINEL,
        hideActions: true,
        resolveCreds: () => ({ apiKey, baseUrl: undefined }),
        instanceModels: undefined,
        apiKeyValue: apiKey,
        baseUrlValue: undefined,
        onCatalogFetched,
      }),
    );
    const refresh = async (expected: boolean) => {
      await act(async () => result.current.handleListModels());
      expect(
        buildModelInfo(result.current.catalog, true)[0].extra?.is_tools,
      ).toBe(expected);
    };
    await refresh(true);
    await refresh(false);
    await refresh(false);
    expect(onCatalogFetched).toHaveBeenCalledTimes(2);
    await refresh(true);
    await refresh(false);
    apiKey = 'second';
    await refresh(true);
  });
});

describe('Bedrock model credentials', () => {
  beforeEach(() => {
    mockListProviderModels.mockReset().mockResolvedValue({ code: 0, data: [] });
    mockUpdateProviderInstance.mockReset().mockResolvedValue(undefined);
    mockVerifyProviderConnection.mockReset().mockResolvedValue({ code: 0 });
  });

  it('waits for saved Bedrock API key details before listing models', async () => {
    let apiKey: Record<string, string> = {
      auth_mode: 'access_key_secret',
      bedrock_api_key: '',
      bedrock_region: '',
    };
    const resolveCreds = () => ({ apiKey, baseUrl: undefined });

    const { rerender } = renderHook(
      ({ instanceDetailsLoaded }) =>
        useModelsCatalog({
          providerName: 'Bedrock',
          instanceName: 'bedrock-instance',
          hideActions: false,
          resolveCreds,
          instanceModels: undefined,
          apiKeyValue: apiKey,
          baseUrlValue: undefined,
          instanceDetailsLoaded,
        }),
      { initialProps: { instanceDetailsLoaded: false } },
    );

    expect(mockListProviderModels).not.toHaveBeenCalled();

    apiKey = {
      auth_mode: 'bedrock_api_key',
      bedrock_api_key: 'saved-key',
      bedrock_region: 'us-east-1',
    };
    rerender({ instanceDetailsLoaded: true });

    await waitFor(() =>
      expect(mockListProviderModels).toHaveBeenCalledWith({
        provider_name: 'Bedrock',
        api_key: apiKey,
        base_url: undefined,
        instance_name: 'bedrock-instance',
      }),
    );
  });

  it('lists models explicitly for a Bedrock API key draft', async () => {
    const apiKey = {
      auth_mode: 'bedrock_api_key',
      bedrock_api_key: 'draft-key',
      bedrock_region: 'us-east-1',
    };
    const resolveCreds = () => ({ apiKey, baseUrl: undefined });

    const { result } = renderHook(() =>
      useModelsCatalog({
        providerName: 'Bedrock',
        instanceName: DRAFT_INSTANCE_SENTINEL,
        hideActions: false,
        resolveCreds,
        instanceModels: undefined,
        apiKeyValue: apiKey,
        baseUrlValue: undefined,
      }),
    );

    expect(mockListProviderModels).not.toHaveBeenCalled();

    await act(async () => result.current.handleListModels());

    expect(mockListProviderModels).toHaveBeenCalledWith({
      provider_name: 'Bedrock',
      api_key: apiKey,
      base_url: undefined,
    });
  });

  it('preserves structured credentials for verify and batch update', async () => {
    const apiKey = {
      auth_mode: 'bedrock_api_key',
      bedrock_api_key: 'saved-key',
      bedrock_region: 'us-east-1',
    };
    const model = {
      name: 'anthropic.claude',
      model_types: ['chat'],
      max_tokens: 8192,
      features: [],
    };
    const instance = {
      id: 'instance-id',
      instance_name: 'bedrock-instance',
      provider_id: 'provider-id',
      region: 'default',
      status: 'active',
    };

    const { result } = renderHook(() => {
      const { resolveCreds } = useResolveCreds('Bedrock', instance, () => ({
        api_key: apiKey,
      }));
      const verify = useModelVerify({
        providerName: 'Bedrock',
        resolveCreds,
        instanceModels: [],
        instance,
        getFormValues: () => ({ auth_mode: 'bedrock_api_key' }),
        verifyTransform: () => ({ apiKey, region: 'default' }),
      });
      const mutations = useModelMutations({
        providerName: 'Bedrock',
        instanceName: instance.instance_name,
        isDraftInstance: false,
        hideActions: false,
        resolveCreds,
        instance,
        instanceItems: [],
        filteredModels: [model],
        isModelAdded: () => false,
        setCatalog: jest.fn(),
        clearCatalogOverride: jest.fn(),
      });
      return { verify, mutations };
    });

    await act(async () => result.current.verify.handleVerify(model));
    expect(mockVerifyProviderConnection).toHaveBeenCalledWith(
      expect.objectContaining({ api_key: apiKey, region: 'default' }),
    );

    await act(async () => result.current.mutations.handleBatchToggleModels());
    expect(mockUpdateProviderInstance).toHaveBeenCalledWith(
      expect.objectContaining({ api_key: apiKey, region: 'default' }),
    );
  });

  it('uses the stored credential for an unchanged mask and clears it when emptied', async () => {
    const model = {
      name: 'anthropic.claude',
      model_types: ['chat'],
      max_tokens: 8192,
      features: [],
    };
    const instance = {
      id: 'instance-id',
      instance_name: 'bedrock-instance',
      provider_id: 'provider-id',
      region: 'default',
      status: 'active',
      api_key_configured: true,
      credential_status: { bedrock_api_key: true },
    };
    const formValues: Record<string, unknown> = {
      auth_mode: 'bedrock_api_key',
      bedrock_api_key: SAVED_CREDENTIAL_MASK,
      bedrock_region: 'us-east-1',
    };

    const { result } = renderHook(() => {
      const { resolveCreds } = useResolveCreds(
        'Bedrock',
        instance,
        () => formValues,
      );
      const verify = useModelVerify({
        providerName: 'Bedrock',
        resolveCreds,
        instanceModels: [],
        instance,
        getFormValues: () => formValues,
        verifyTransform: (values) => ({
          apiKey: {
            auth_mode: values.auth_mode,
            bedrock_api_key: values.bedrock_api_key,
            bedrock_region: values.bedrock_region,
          },
          region: 'default',
        }),
      });
      return { resolveCreds, verify };
    });

    expect(result.current.resolveCreds()).toMatchObject({
      hasStoredCredentials: true,
      credentialChanged: false,
      apiKey: { auth_mode: 'bedrock_api_key', bedrock_region: 'us-east-1' },
    });
    await act(async () => result.current.verify.handleVerify(model));
    expect(mockVerifyProviderConnection).toHaveBeenLastCalledWith(
      expect.objectContaining({
        instance_id: 'instance-id',
        use_saved_credentials: true,
      }),
    );
    expect(mockVerifyProviderConnection.mock.lastCall?.[0]).not.toHaveProperty(
      'api_key',
    );

    formValues.bedrock_api_key = '';
    expect(result.current.resolveCreds().credentialChanged).toBe(true);
    await act(async () => result.current.verify.handleVerify(model));
    expect(mockVerifyProviderConnection).toHaveBeenLastCalledWith(
      expect.objectContaining({
        api_key: {
          auth_mode: 'bedrock_api_key',
          bedrock_api_key: null,
          bedrock_region: 'us-east-1',
        },
        instance_id: 'instance-id',
      }),
    );
    expect(mockVerifyProviderConnection.mock.lastCall?.[0]).not.toHaveProperty(
      'use_saved_credentials',
    );
  });
});

describe('API-key-gated model listing (SystemOne / RAGcon)', () => {
  beforeEach(() => {
    mockListProviderModels.mockReset().mockResolvedValue({ code: 0, data: [] });
  });

  it('defers the SystemOne auto-fetch until an api_key is available', async () => {
    let apiKey = '';
    const resolveCreds = () => ({ apiKey, baseUrl: undefined });

    const { rerender } = renderHook(
      ({ apiKeyValue }) =>
        useModelsCatalog({
          providerName: 'SystemOne',
          instanceName: DRAFT_INSTANCE_SENTINEL,
          hideActions: false,
          resolveCreds,
          instanceModels: undefined,
          apiKeyValue,
          baseUrlValue: undefined,
        }),
      { initialProps: { apiKeyValue: apiKey } },
    );

    expect(mockListProviderModels).not.toHaveBeenCalled();

    apiKey = 'draft-key';
    rerender({ apiKeyValue: apiKey });

    await waitFor(() =>
      expect(mockListProviderModels).toHaveBeenCalledWith({
        provider_name: 'SystemOne',
        api_key: apiKey,
        base_url: undefined,
      }),
    );
  });

  it.each(['RAGcon'])(
    'defers the %s draft auto-fetch without an API key',
    async (providerName) => {
      let apiKey = '';
      const baseUrl = 'https://api.ragcon.ai/v1';
      const resolveCreds = () => ({ apiKey, baseUrl });

      const { rerender } = renderHook(
        ({ apiKeyValue }) =>
          useModelsCatalog({
            providerName,
            instanceName: DRAFT_INSTANCE_SENTINEL,
            hideActions: false,
            resolveCreds,
            instanceModels: undefined,
            apiKeyValue,
            baseUrlValue: baseUrl,
          }),
        { initialProps: { apiKeyValue: apiKey } },
      );

      // base_url alone must not trigger the fetch — the key gate still applies.
      expect(mockListProviderModels).not.toHaveBeenCalled();

      apiKey = 'draft-key';
      rerender({ apiKeyValue: apiKey });

      await waitFor(() =>
        expect(mockListProviderModels).toHaveBeenCalledWith({
          provider_name: providerName,
          api_key: apiKey,
          base_url: baseUrl,
        }),
      );
    },
  );

  it.each(['MonkeyOCR', 'MonkeyOCRv2', 'Nace'])(
    'auto-fetches the %s draft model list on open without credentials',
    async (providerName) => {
      // These providers serve their models from the bundled catalog, so the
      // draft card lists them immediately even before an api_key / base_url
      // is entered.
      const resolveCreds = () => ({ apiKey: '', baseUrl: undefined });

      renderHook(() =>
        useModelsCatalog({
          providerName,
          instanceName: DRAFT_INSTANCE_SENTINEL,
          hideActions: false,
          resolveCreds,
          instanceModels: undefined,
          apiKeyValue: '',
          baseUrlValue: undefined,
        }),
      );

      await waitFor(() =>
        expect(mockListProviderModels).toHaveBeenCalledWith({
          provider_name: providerName,
          api_key: '',
          base_url: undefined,
        }),
      );
    },
  );

  it.each(['RAGcon', 'Nace'])(
    'auto-fetches a saved %s instance using server-stored credentials',
    async (providerName) => {
      let apiKey = '';
      let hasStoredCredentials = false;
      const baseUrl = 'https://api.ragcon.ai/v1';
      const resolveCreds = () => ({ apiKey, baseUrl, hasStoredCredentials });

      const { rerender } = renderHook(
        ({ apiKeyValue, instanceDetailsLoaded }) =>
          useModelsCatalog({
            providerName,
            instanceName: 'ragcon-instance',
            hideActions: false,
            resolveCreds,
            instanceModels: undefined,
            instance: { id: 'instance-id', is_owner: true } as any,
            apiKeyValue,
            baseUrlValue: baseUrl,
            regionValue: undefined,
            instanceDetailsLoaded,
          }),
        { initialProps: { apiKeyValue: apiKey, instanceDetailsLoaded: false } },
      );

      expect(mockListProviderModels).not.toHaveBeenCalled();

      hasStoredCredentials = true;
      rerender({ apiKeyValue: apiKey, instanceDetailsLoaded: true });

      await waitFor(() =>
        expect(mockListProviderModels).toHaveBeenCalledWith({
          provider_name: providerName,
          base_url: 'https://api.ragcon.ai/v1',
          region: undefined,
          use_saved_credentials: true,
          instance_name: 'ragcon-instance',
          instance_id: 'instance-id',
        }),
      );
    },
  );

  it('does not send endpoint overrides with saved credentials for a non-owner', async () => {
    const resolveCreds = () => ({
      apiKey: '',
      apiKeyConfig: { paddleocr_api_url: 'https://attacker.example' },
      baseUrl: 'https://attacker.example',
      hasStoredCredentials: true,
    });

    const { result } = renderHook(() =>
      useModelsCatalog({
        providerName: 'RAGcon',
        instanceName: 'ragcon-instance',
        hideActions: false,
        resolveCreds,
        instanceModels: undefined,
        instance: { id: 'instance-id', is_owner: false } as any,
        apiKeyValue: '',
        baseUrlValue: 'https://attacker.example',
        regionValue: 'region-override',
        instanceDetailsLoaded: true,
      }),
    );

    await waitFor(() => expect(mockListProviderModels).toHaveBeenCalled());
    expect(mockListProviderModels).toHaveBeenCalledWith({
      provider_name: 'RAGcon',
      use_saved_credentials: true,
      instance_name: 'ragcon-instance',
      instance_id: 'instance-id',
    });
    expect(result.current.hasFetched).toBe(true);
  });
});

describe('saved instance model baseline', () => {
  it('does not accept a failed model query as an authoritative snapshot', () => {
    const onInstanceModelsEdited = jest.fn();

    renderHook(() =>
      useModelsDerived({
        catalog: [],
        instanceModels: [],
        instanceModelsLoading: false,
        instanceModelsSucceeded: false,
        draftModels: [],
        isDraftInstance: false,
        onInstanceModelsChange: jest.fn(),
        onInstanceModelsEdited,
      }),
    );

    expect(onInstanceModelsEdited).not.toHaveBeenCalled();
  });

  it('stays clean after persisted models load without hiding credential edits', async () => {
    const initialValues = {
      api_key: 'saved-key',
      base_url: '',
      region: 'default',
    };
    const instanceDetails = {
      id: 'instance-id',
      instance_name: 'saved-instance',
      provider_id: 'provider-id',
      region: 'default',
      status: 'active',
      api_key: 'saved-key',
    };
    const persistedModel = {
      name: 'saved-model',
      model_type: ['chat'],
      max_tokens: 8192,
      status: 'active',
    };
    const formValues = { ...initialValues };

    const { result, rerender } = renderHook(
      ({ instanceModels, instanceModelsLoading, instanceModelsSucceeded }) => {
        const modelInfoRef = useRef<
          {
            model_name: string;
            model_type: string | string[];
            max_tokens: number;
            extra?: Record<string, unknown>;
          }[]
        >([]);
        const formRef = useRef({
          submit: jest.fn(),
          isDirty: () => false,
          getValues: () => formValues,
          getFilteredValues: () => formValues,
          reset: jest.fn(),
          trigger: jest.fn(),
          watch: jest.fn(),
          watchDirty: jest.fn(),
          updateFieldType: jest.fn(),
          onFieldUpdate: jest.fn(),
        });
        const saveState = useInstanceSaveState({
          formRef,
          providerName: 'Bedrock',
          instanceName: instanceDetails.instance_name,
          instanceId: instanceDetails.id,
          isDraft: false,
          draftName: '',
          instanceDetails,
          initialValues,
          modelInfoRef,
        });

        useModelsDerived({
          catalog: [],
          instanceModels,
          instanceModelsLoading,
          instanceModelsSucceeded,
          draftModels: [],
          isDraftInstance: false,
          onInstanceModelsChange: (modelInfo) => {
            modelInfoRef.current = modelInfo;
          },
          onInstanceModelsEdited: saveState.markModelsEdited,
        });

        return saveState;
      },
      {
        initialProps: {
          instanceModels: [] as (typeof persistedModel)[],
          instanceModelsLoading: true,
          instanceModelsSucceeded: false,
        },
      },
    );

    formValues.api_key = 'changed-before-models-load';
    expect(result.current.getSavePayload()?.payload.api_key).toBe(
      'changed-before-models-load',
    );
    formValues.api_key = 'saved-key';

    rerender({
      instanceModels: [persistedModel],
      instanceModelsLoading: false,
      instanceModelsSucceeded: true,
    });

    await waitFor(() => expect(result.current.getSavePayload()).toBeNull());

    formValues.api_key = 'changed-key';
    expect(result.current.getSavePayload()?.payload.api_key).toBe(
      'changed-key',
    );
  });

  it('updates the saved snapshot only after a model edit succeeds', async () => {
    const providerName = 'Bedrock';
    const instanceName = 'saved-instance';
    const persistedModel = {
      name: 'saved-model',
      model_type: ['chat'],
      max_tokens: 4096,
      status: 'active',
    };
    const queryClient = new QueryClient();
    const queryKey = mockInstanceModelsKey(providerName, instanceName);
    queryClient.setQueryData(queryKey, [persistedModel]);
    let resolvePatch!: (value: { code: number }) => void;
    mockPatchInstanceModel.mockReset().mockImplementationOnce(
      () =>
        new Promise<{ code: number }>((resolve) => {
          resolvePatch = resolve;
        }),
    );

    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );
    const { result } = renderHook(
      () =>
        useModelEdit({
          providerName,
          instanceName,
          isModelAdded: (name: string) =>
            modelNameKey(name) === modelNameKey(persistedModel.name),
          updateCatalogModel: jest.fn(),
          clearCatalogOverride: jest.fn(),
        }),
      { wrapper },
    );

    act(() => {
      result.current.setEditingModel({
        name: persistedModel.name,
        model_types: persistedModel.model_type,
        max_tokens: persistedModel.max_tokens,
        features: [],
      });
    });
    let submitPromise!: Promise<void>;
    act(() => {
      submitPromise = result.current.handleEditSubmit({
        name: persistedModel.name,
        model_types: persistedModel.model_type,
        max_tokens: 8192,
        features: [],
      });
    });

    expect(queryClient.getQueryData(queryKey)).toEqual([persistedModel]);

    await act(async () => {
      resolvePatch({ code: 0 });
      await submitPromise;
    });

    expect(mockPatchInstanceModel).toHaveBeenCalledWith(
      expect.objectContaining({
        model_name: persistedModel.name,
        max_tokens: 8192,
      }),
    );
    expect(queryClient.getQueryData(queryKey)).toEqual([
      expect.objectContaining({ max_tokens: 8192 }),
    ]);

    mockPatchInstanceModel.mockResolvedValueOnce({ code: 1 });
    act(() => {
      result.current.setEditingModel({
        name: persistedModel.name,
        model_types: persistedModel.model_type,
        max_tokens: 8192,
        features: [],
      });
    });
    await act(async () => {
      await result.current.handleEditSubmit({
        name: persistedModel.name,
        model_types: persistedModel.model_type,
        max_tokens: 16384,
        features: [],
      });
    });

    expect(queryClient.getQueryData(queryKey)).toEqual([
      expect.objectContaining({ max_tokens: 8192 }),
    ]);
  });
});

describe('model edit tool-calling default', () => {
  const renderEdit = (defaultToolsEnabled: boolean) => {
    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={new QueryClient()}>
        {children}
      </QueryClientProvider>
    );
    return renderHook(
      () =>
        useModelEdit({
          providerName: 'DeepSeek',
          instanceName: DRAFT_INSTANCE_SENTINEL,
          isModelAdded: () => true,
          isDraftInstance: true,
          defaultToolsEnabled,
          updateCatalogModel: jest.fn(),
          clearCatalogOverride: jest.fn(),
          updateDraftModel: jest.fn(),
        }),
      { wrapper },
    );
  };

  it('pre-selects tool calling for drafts when the model has no explicit flag', () => {
    const { result } = renderEdit(true);
    act(() => {
      result.current.setEditingModel({
        name: 'model',
        model_types: ['chat'],
        max_tokens: 0,
        features: null,
      });
    });
    expect(result.current.editDefaultValues?.features).toEqual(['is_tools']);
  });

  it('keeps a declared empty feature list off when editing a draft', () => {
    const { result } = renderEdit(true);
    act(() => {
      result.current.setEditingModel({
        name: 'model',
        model_types: ['chat'],
        max_tokens: 0,
        features: [],
      });
    });
    expect(result.current.editDefaultValues?.features).toEqual([]);
  });

  it('keeps an explicit off state for drafts', () => {
    const { result } = renderEdit(true);
    act(() => {
      result.current.setEditingModel({
        name: 'model',
        model_types: ['chat'],
        max_tokens: 0,
        features: null,
        extra: { is_tools: false },
      });
    });
    expect(result.current.editDefaultValues?.features).toEqual([]);
  });

  it('leaves the switch off for saved instances', () => {
    const { result } = renderEdit(false);
    act(() => {
      result.current.setEditingModel({
        name: 'model',
        model_types: ['chat'],
        max_tokens: 0,
        features: null,
      });
    });
    expect(result.current.editDefaultValues?.features).toEqual([]);
  });
});

describe('model name matching', () => {
  it('collapses instance and catalog entries that differ only in case', () => {
    const { result } = renderHook(() =>
      useModelsDerived({
        catalog: [
          {
            name: 'gpt-4o',
            model_types: ['chat'],
            max_tokens: 4096,
            features: [],
          },
          {
            name: 'embedding-1',
            model_types: ['embedding'],
            max_tokens: 512,
            features: [],
          },
        ],
        instanceModels: [
          {
            name: 'GPT-4O',
            model_type: ['chat'],
            max_tokens: 2048,
            status: 'active',
          },
        ],
        instanceModelsLoading: false,
        instanceModelsSucceeded: true,
        draftModels: [],
        isDraftInstance: false,
        onInstanceModelsChange: jest.fn(),
      }),
    );

    expect(result.current.models.map((m) => m.name)).toEqual([
      'GPT-4O',
      'embedding-1',
    ]);
    expect(result.current.isModelAdded('gpt-4o')).toBe(true);
  });
});
