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

import { useUpdateKnowledge } from '@/hooks/use-knowledge-request';
import { renderHook } from '@testing-library/react';
import { useSaveDatasetSetting } from './hooks';

let mockFeatureFlags = {
  loading: false,
  chatChannelsEnabled: true,
  dataSourceSyncEnabled: true,
};

jest.mock('@/hooks/use-system-request', () => ({
  useFeatureFlags: () => mockFeatureFlags,
}));
jest.mock('@/hooks/use-knowledge-request', () => ({
  useFetchDatasetPipelineConfiguration: jest.fn(),
  useUpdateKnowledge: jest.fn(),
}));
jest.mock('@/pages/user-setting/data-source/constant', () => ({
  useDataSourceInfo: jest.fn(() => ({ dataSourceInfo: {} })),
}));
jest.mock('@/services/knowledge-service', () => ({
  checkEmbedding: jest.fn(),
}));

const mockUseUpdateKnowledge = jest.mocked(useUpdateKnowledge);

describe('useSaveDatasetSetting parser_config metadata scoping', () => {
  beforeEach(() => {
    mockUseUpdateKnowledge.mockReset();
    mockFeatureFlags = {
      loading: false,
      chatChannelsEnabled: true,
      dataSourceSyncEnabled: true,
    };
  });

  function setup() {
    const saveKnowledgeConfiguration = jest.fn();
    mockUseUpdateKnowledge.mockReturnValue({
      saveKnowledgeConfiguration,
      loading: false,
    } as never);
    const {
      result: { current },
    } = renderHook(() => useSaveDatasetSetting());
    return { handleSave: current.handleSave, saveKnowledgeConfiguration };
  }

  it('keeps the extractor node metadata authoritative and emits no flat metadata key', async () => {
    const { handleSave, saveKnowledgeConfiguration } = setup();

    await handleSave({
      parse_type: 'built-in',
      parser_config: {
        'Extractor:AutoExtractDefault': {
          llm_id: 'llm-a',
          metadata: {
            enabled: true,
            metadata: [],
            built_in_metadata: [{ key: 'update_time', type: 'time' }],
          },
        },
        metadata: {
          enabled: false,
          metadata: [],
          built_in_metadata: [],
        },
      },
    } as never);

    const payload = saveKnowledgeConfiguration.mock.calls[0][0];
    // The Go backend requires component-scoped keys: no flat `metadata` transport
    // key is emitted, and the extractor node's own metadata wins over any stale
    // top-level copy present in the form payload.
    expect(payload.parser_config).not.toHaveProperty('metadata');
    expect(
      payload.parser_config['Extractor:AutoExtractDefault'].metadata,
    ).toEqual({
      enabled: true,
      metadata: [],
      built_in_metadata: [{ key: 'update_time', type: 'time' }],
    });
  });

  it('does not emit a flat metadata key when the pipeline has no extractor', async () => {
    const { handleSave, saveKnowledgeConfiguration } = setup();

    await handleSave({
      parse_type: 'built-in',
      parser_config: {
        'Tokenizer:SomeNode': { fields: 'text' },
        metadata: {
          enabled: true,
          metadata: [],
          built_in_metadata: [],
        },
      },
    } as never);

    const payload = saveKnowledgeConfiguration.mock.calls[0][0];
    expect(payload.parser_config).not.toHaveProperty('metadata');
    expect(payload.parser_config['Tokenizer:SomeNode']).toEqual({
      fields: 'text',
    });
  });
});

describe('useSaveDatasetSetting pipeline_version_id passthrough', () => {
  beforeEach(() => {
    mockUseUpdateKnowledge.mockReset();
    mockFeatureFlags = {
      loading: false,
      chatChannelsEnabled: true,
      dataSourceSyncEnabled: true,
    };
  });

  function setup() {
    const saveKnowledgeConfiguration = jest.fn();
    mockUseUpdateKnowledge.mockReturnValue({
      saveKnowledgeConfiguration,
      loading: false,
    } as never);
    const {
      result: { current },
    } = renderHook(() => useSaveDatasetSetting());
    return { handleSave: current.handleSave, saveKnowledgeConfiguration };
  }

  it('passes a pinned pipeline_version_id through in pipeline mode', async () => {
    const { handleSave, saveKnowledgeConfiguration } = setup();

    await handleSave({
      parse_type: 2,
      pipeline_id: 'canvas-1',
      pipeline_version_id: 'v-1',
    } as never);

    const payload = saveKnowledgeConfiguration.mock.calls[0][0];
    expect(payload.pipeline_version_id).toBe('v-1');
  });

  it('keeps an explicit empty pipeline_version_id (track latest)', async () => {
    const { handleSave, saveKnowledgeConfiguration } = setup();

    await handleSave({
      parse_type: 2,
      pipeline_id: 'canvas-1',
      pipeline_version_id: '',
    } as never);

    const payload = saveKnowledgeConfiguration.mock.calls[0][0];
    expect(payload.pipeline_version_id).toBe('');
  });

  it('drops pipeline_version_id in built-in mode', async () => {
    const { handleSave, saveKnowledgeConfiguration } = setup();

    await handleSave({
      parse_type: 1,
      parser_id: 'naive',
      pipeline_version_id: 'v-1',
    } as never);

    const payload = saveKnowledgeConfiguration.mock.calls[0][0];
    expect(payload.pipeline_version_id).toBeUndefined();
    expect(payload.pipeline_id).toBeUndefined();
  });

  it('omits connectors from the save payload when data source sync is disabled', async () => {
    mockFeatureFlags = {
      loading: false,
      chatChannelsEnabled: true,
      dataSourceSyncEnabled: false,
    };
    const { handleSave, saveKnowledgeConfiguration } = setup();

    await handleSave({
      name: 'Renamed',
      parse_type: 1,
      parser_id: 'naive',
      connectors: [{ id: 'conn-1', auto_parse: '1' }],
    } as never);

    const payload = saveKnowledgeConfiguration.mock.calls[0][0];
    expect(payload.name).toBe('Renamed');
    expect('connectors' in payload).toBe(false);
  });
});
