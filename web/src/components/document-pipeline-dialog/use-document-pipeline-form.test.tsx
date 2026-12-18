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

import { renderHook, act, waitFor } from '@testing-library/react';

jest.mock('react-i18next', () => ({
  ...jest.requireActual('react-i18next'),
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/use-pipeline-operator', () => ({
  useActiveTab: () => ({ activeTab: '', setActiveTab: jest.fn() }),
  usePipelineOperatorNodes: jest.requireActual('@/hooks/use-pipeline-operator')
    .usePipelineOperatorNodes,
  useResetParserConfigOnPipelineChange: jest.requireActual(
    '@/hooks/use-pipeline-operator',
  ).useResetParserConfigOnPipelineChange,
}));

// The hook now fetches the canvas version list itself and derives the latest
// id reactively, so we mock the fetch and drive it via a mutable array.
let mockVersionsLoading = false;
let mockDefinition: {
  dsl?: { components: object };
  loading: boolean;
} = { loading: false };
jest.mock('@/ee/hooks/use-pipeline-operator-private', () => ({
  usePipelineOperatorNodesPrivate: () => ({
    operatorNodes: [],
    loading: false,
  }),
}));
let mockVersions: Array<{ id: string; version?: number; name?: string }> = [];
jest.mock('@/hooks/use-pipeline-version-request', () => ({
  useFetchPipelineVersionList: () => ({
    data: mockVersions,
    loading: mockVersionsLoading,
    isError: false,
  }),
  useFetchPipelineVersionCatalog: () => ({
    data: [{ id: 'canvas-1', name: 'Pipeline', versions: mockVersions }],
    loading: mockVersionsLoading,
    isError: false,
  }),
}));
jest.mock('@/hooks/use-agent-request', () => ({
  useFetchPipelineDslByPipelineId: () => mockDefinition,
  useFetchBuiltinPipelines: () => ({ options: [], loading: false }),
}));

jest.mock('@/components/compilation-template-form-field', () => ({}));

import { useDocumentPipelineForm } from './use-document-pipeline-form';

function renderForm(props: any) {
  return renderHook((p: any) => useDocumentPipelineForm(p), {
    initialProps: props,
  });
}

describe('useDocumentPipelineForm pipeline_version_id default (design S8: never show Latest version)', () => {
  beforeEach(() => {
    mockVersions = [];
  });

  it('adopts the latest concrete version for an unpinned document (R1a)', () => {
    mockVersions = [{ id: 'v2', version: 2, name: 'v2' }];
    const { result } = renderForm({
      parserId: 'naive',
      pipelineId: 'canvas-1',
      pipelineVersionId: undefined,
    });
    expect(result.current.form.getValues('pipeline_version_id')).toBe('v2');
  });

  it('keeps an explicitly pinned version instead of overriding to latest (R1b)', () => {
    mockVersions = [{ id: 'v2', version: 2, name: 'v2' }];
    const { result } = renderForm({
      parserId: 'naive',
      pipelineId: 'canvas-1',
      pipelineVersionId: 'v1',
    });
    expect(result.current.form.getValues('pipeline_version_id')).toBe('v1');
  });

  it('stays empty when there is no version list at all (R1c)', () => {
    mockVersions = [];
    const { result } = renderForm({
      parserId: 'naive',
      pipelineId: undefined,
      pipelineVersionId: undefined,
    });
    expect(result.current.form.getValues('pipeline_version_id')).toBe('');
  });

  it('adopts the latest version once the list loads after mount (R1d, async)', () => {
    mockVersions = [];
    const { result, rerender } = renderForm({
      parserId: 'naive',
      pipelineId: 'canvas-1',
      pipelineVersionId: undefined,
    });
    expect(result.current.form.getValues('pipeline_version_id')).toBe('');
    mockVersions = [{ id: 'v3', version: 3, name: 'v3' }];
    act(() => {
      rerender({
        parserId: 'naive',
        pipelineId: 'canvas-1',
        pipelineVersionId: undefined,
      });
    });
    expect(result.current.form.getValues('pipeline_version_id')).toBe('v3');
  });
});

describe('useDocumentPipelineForm versionOutdated', () => {
  beforeEach(() => {
    mockVersions = [];
  });

  it('is true when the pinned version differs from the latest (Pipeline mode)', () => {
    mockVersions = [{ id: 'v2', version: 2, name: 'v2' }];
    const { result } = renderForm({
      parserId: 'naive',
      pipelineId: 'canvas-1',
      pipelineVersionId: 'v1',
    });
    expect(result.current.versionOutdated).toBe(true);
  });

  it('is false when the pinned version is the latest (Pipeline mode)', () => {
    mockVersions = [{ id: 'v2', version: 2, name: 'v2' }];
    const { result } = renderForm({
      parserId: 'naive',
      pipelineId: 'canvas-1',
      pipelineVersionId: 'v2',
    });
    expect(result.current.versionOutdated).toBe(false);
  });

  it('is false in BuiltIn mode even when a stale pin survives in the form', () => {
    // A pipeline→builtin switch clears pipeline_id but the backend keeps
    // pipeline_version_id, so a reopened dialog seeds the stale pin; the bang
    // must not show beside a builtin parser.
    mockVersions = [{ id: 'v2', version: 2, name: 'v2' }];
    const { result } = renderForm({
      parserId: 'naive',
      pipelineId: undefined,
      pipelineVersionId: 'v1',
    });
    expect(result.current.form.getValues('pipeline_version_id')).toBe('v1');
    expect(result.current.versionOutdated).toBe(false);
  });
});

it('waits for version prefill and its definition before validating document settings', async () => {
  mockVersions = [];
  mockVersionsLoading = true;
  const props = {
    parserId: '',
    pipelineId: 'canvas-1',
    parserConfig: {
      'Parser:alternate': {
        llm_id: 'saved',
        tags: { enabled: true, top_n: 0 },
      },
    },
  };
  const { result, rerender } = renderForm(props);
  const saved = jest.fn();
  const invalid = jest.fn();
  const submit = () =>
    act(async () => {
      await result.current.form.handleSubmit(saved, invalid)();
    });
  expect(result.current.operatorNodesLoading).toBe(true);
  await submit();
  expect(Object.keys(invalid.mock.lastCall[0])).toEqual(['pipeline_id']);
  mockVersionsLoading = false;
  rerender(props);
  expect(result.current.parserOptionMissing).toBe(true);
  mockVersions = [{ id: 'latest', name: 'latest' }];
  mockDefinition = { loading: true };
  rerender(props);
  expect(result.current.form.getValues('pipeline_version_id')).toBe('latest');
  await submit();
  expect(saved).not.toHaveBeenCalled();
  mockDefinition = { loading: false, dsl: { components: {} } };
  rerender(props);
  await submit();
  expect(Object.keys(invalid.mock.lastCall[0])).toEqual(['pipeline_id']);
  mockDefinition = {
    loading: false,
    dsl: {
      components: {
        File: { obj: { component_name: 'File' } },
        'Parser:alternate': {
          obj: {
            component_name: 'Extractor',
            params: {},
          },
        },
      },
    },
  };
  rerender(props);
  await waitFor(() =>
    expect(
      result.current.form.getFieldState('pipeline_id').error,
    ).toBeUndefined(),
  );
  expect(
    result.current.form.getValues('parser_config')?.['Parser:alternate'].llm_id,
  ).toBe('saved');
  await submit();
  expect(
    invalid.mock.lastCall[0].parser_config['Parser:alternate'].tags.top_n,
  ).toBeDefined();

  act(() => {
    result.current.handleOperatorValuesChange('Parser:alternate', {
      llm_id: 'edited',
      tags: { enabled: false, top_n: 0 },
    });
  });
  mockDefinition = {
    ...mockDefinition,
    dsl: { components: { ...mockDefinition.dsl!.components } },
  };
  rerender(props);
  await submit();
  expect(result.current.buildSubmitData(saved.mock.lastCall[0])).toMatchObject({
    pipeline_version_id: 'latest',
    parser_config: {
      'Parser:alternate': {
        llm_id: 'edited',
        tags: { enabled: false, top_n: 0 },
      },
    },
  });
});
