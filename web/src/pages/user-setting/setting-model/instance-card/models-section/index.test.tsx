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

import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react';

import { ModelsSection } from '.';
import { DRAFT_INSTANCE_SENTINEL } from './hooks';

const mockListProviderModels = jest.fn();

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: (key: string) => key }),
  useCommonTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('@/hooks/use-llm-request', () => ({
  useAddInstanceModel: () => ({ addInstanceModel: jest.fn() }),
  useDeleteInstanceModels: () => ({ deleteInstanceModels: jest.fn() }),
  useFetchInstanceModels: () => ({
    data: undefined,
    loading: false,
    isSuccess: false,
  }),
  useListProviderModels: () => ({
    listProviderModels: mockListProviderModels,
  }),
  usePatchInstanceModel: () => ({ patchInstanceModel: jest.fn() }),
  useUpdateProviderInstance: () => ({ updateProviderInstance: jest.fn() }),
  useVerifyProviderConnection: () => ({ verifyProviderConnection: jest.fn() }),
}));
jest.mock('@/services/llm-service', () => ({ __esModule: true, default: {} }));
jest.mock('@tanstack/react-query', () => ({
  ...jest.requireActual('@tanstack/react-query'),
  useQueryClient: () => ({}),
}));
jest.mock('@/components/dynamic-form', () => ({
  FormFieldType: new Proxy({}, { get: (_t, key) => String(key) }),
}));
jest.mock('../../provider-schema/hooks', () => ({
  useProviderFields: jest.fn(),
}));
jest.mock('../use-custom-model-fields', () => ({
  useCustomModelFields: () => [],
}));
jest.mock('@/components/confirm-delete-dialog', () => ({
  ConfirmDeleteDialog: ({ children }: any) => children,
}));
jest.mock('./components/model-row', () => ({
  ModelRow: ({ model, onRemove }: any) => (
    <button onClick={onRemove}>remove {model.name}</button>
  ),
}));
jest.mock('../add-custom-model-dialog', () => ({
  AddCustomModelDialog: ({ title, onSubmit }: any) => (
    <button
      onClick={() => onSubmit({ name: 'my-custom', model_types: ['chat'] })}
    >
      submit {title}
    </button>
  ),
}));

const listing = (...names: string[]) => ({
  code: 0,
  data: names.map((name) => ({ name, model_types: ['chat'] })),
});

describe('ModelsSection draft models', () => {
  const click = (element: HTMLElement) =>
    act(async () => {
      fireEvent.click(element);
    });
  const list = async (result: unknown) => {
    mockListProviderModels.mockResolvedValueOnce(result);
    await click(screen.getByTestId('models-list-button'));
  };
  const renderDraft = (
    providerName: string,
    formValues: Record<string, string>,
  ) => {
    const onInstanceModelsChange = jest.fn();
    render(
      <ModelsSection
        providerName={providerName}
        instanceName={DRAFT_INSTANCE_SENTINEL}
        getFormValues={() => formValues}
        onInstanceModelsChange={onInstanceModelsChange}
      />,
    );
    return () =>
      onInstanceModelsChange.mock.lastCall[0].map(
        (model: { model_name: string }) => model.model_name,
      );
  };
  const googleCloudForm = () => ({
    google_project_id: 'project-1',
    google_region: 'global',
    google_service_account_key: 'fake-key',
  });

  it('drops Google Cloud models the next live listing no longer returns', async () => {
    const formValues = googleCloudForm();
    const saved = renderDraft('Google Cloud', formValues);

    await list(listing('everywhere', 'global-only', 'unwanted'));
    await click(screen.getByText('submit addCustomModelTitle'));
    await click(screen.getByText('remove unwanted'));
    expect(saved()).toEqual(['everywhere', 'global-only', 'my-custom']);

    // A failed listing says nothing about availability.
    await list({ code: 102, data: null });
    expect(saved()).toEqual(['everywhere', 'global-only', 'my-custom']);

    formValues.google_region = 'europe-west4';
    await list(listing('everywhere', 'unwanted', 'regional'));
    expect(saved()).toEqual(['everywhere', 'my-custom', 'regional']);
    expect(screen.queryByText('remove global-only')).toBeNull();
  });

  it('ignores a listing for a region the user has since changed', async () => {
    const formValues = googleCloudForm();
    formValues.google_region = 'europe-west4';
    const saved = renderDraft('Google Cloud', formValues);
    await list(listing('everywhere', 'regional'));

    formValues.google_region = 'global';
    let respond: (result: unknown) => void = () => {};
    mockListProviderModels.mockReturnValueOnce(
      new Promise((resolve) => {
        respond = resolve;
      }),
    );
    await click(screen.getByTestId('models-list-button'));
    formValues.google_region = 'europe-west4';
    await act(async () => respond(listing('everywhere', 'global-only')));

    expect(saved()).toEqual(['everywhere', 'regional']);
  });

  it('keeps a custom model that only some listings return', async () => {
    const saved = renderDraft('Google Cloud', googleCloudForm());

    await click(screen.getByText('submit addCustomModelTitle'));
    await list(listing('everywhere', 'my-custom'));
    await list(listing('everywhere'));

    expect(saved()).toEqual(['my-custom', 'everywhere']);
  });

  it('keeps live models when a listing without a key returns the catalog', async () => {
    const formValues = googleCloudForm();
    const saved = renderDraft('Google Cloud', formValues);

    await list(listing('everywhere', 'live-only'));
    formValues.google_service_account_key = '';
    await list(listing('everywhere'));

    expect(saved()).toEqual(['everywhere', 'live-only']);
  });

  it.each([
    ['drops', 'bedrock_api_key', ['everywhere']],
    ['keeps', 'access_key_secret', ['everywhere', 'east-only']],
  ])(
    '%s unlisted Bedrock models with %s',
    async (_name, authMode, expected) => {
      const formValues: Record<string, string> = {
        auth_mode: authMode,
        bedrock_api_key: 'fake-key',
        bedrock_ak: 'fake-ak',
        bedrock_sk: 'fake-sk',
        bedrock_region: 'us-east-1',
      };
      const saved = renderDraft('Bedrock', formValues);

      await list(listing('everywhere', 'east-only'));
      formValues.bedrock_region = 'eu-west-1';
      await list(listing('everywhere'));

      expect(saved()).toEqual(expected);
    },
  );

  it('keeps models of providers that fall back to the bundled catalog', async () => {
    mockListProviderModels.mockResolvedValueOnce(listing('gpt', 'live-only'));
    const saved = renderDraft('OpenAI', { api_key: 'fake-key' });
    await waitFor(() => expect(saved()).toEqual(['gpt', 'live-only']));

    await list(listing('gpt'));

    expect(saved()).toEqual(['gpt', 'live-only']);
  });
});
