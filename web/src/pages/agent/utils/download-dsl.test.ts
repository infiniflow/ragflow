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

jest.mock('@/utils/file-util', () => ({ downloadJsonFile: jest.fn() }));

import { downloadJsonFile } from '@/utils/file-util';
import { downloadDsl } from './download-dsl';

describe('downloadDsl', () => {
  it('writes no TinyFish key from the graph or component copies', () => {
    const tools = () => [
      {
        component_name: 'CustomSearch',
        function_name: 'tinyfish',
        params: { api_key: 'sentinel-function-name', top_n: 5 },
      },
      {
        component_name: 'TinyFishSearch',
        params: { api_key: 'sentinel-component-name' },
      },
      {
        component_name: 'Bing',
        function_name: 'tinyfish',
        params: { api_key: 'sentinel-ui-operator' },
      },
      'web_lookup',
    ];
    const toolParams = () => ({
      tinyfish_search: { api_key: 'sentinel-tool-params' },
      web_lookup: {
        component_name: 'TinyFishSearch',
        api_key: 'sentinel-direct-entry',
      },
    });
    const dsl = {
      graph: {
        nodes: [
          {
            id: 'Agent:0',
            data: {
              label: 'Agent',
              form: { tools: tools(), tool_params: toolParams() },
            },
          },
          {
            id: 'TinyFishSearch:0',
            data: {
              label: 'TinyFishSearch',
              form: { api_key: 'sentinel-node', top_n: 5 },
            },
          },
        ],
      },
      components: {
        'Agent:0': {
          obj: {
            component_name: 'Agent',
            params: { tools: tools(), tool_params: toolParams() },
          },
        },
      },
    };

    downloadDsl(dsl, 'agent');

    const written = JSON.stringify(
      (downloadJsonFile as jest.Mock).mock.calls[0][0],
    );
    expect(written).not.toContain('sentinel-');
    expect(written).toContain('web_lookup');
    expect(JSON.stringify(dsl)).toContain('sentinel-function-name');
  });

  it('removes Context.dev keys from the downloaded workflow', () => {
    const params = {
      tools: [
        {
          component_name: 'ContextDevExtract',
          params: { api_key: 'fixture-key' },
        },
      ],
      tool_params: { contextdev_extract: { api_key: 'fixture-key' } },
    };
    const dsl = {
      graph: { nodes: [{ data: { label: 'Agent', form: params } }] },
      components: {
        'Agent:0': { obj: { component_name: 'Agent', params } },
        'ContextDevExtract:0': {
          obj: {
            component_name: 'ContextDevExtract',
            params: { api_key: 'fixture-key', url: '{sys.query}' },
          },
        },
      },
    };
    downloadDsl(dsl, 'contextdev');
    const written = JSON.stringify(
      (downloadJsonFile as jest.Mock).mock.lastCall[0],
    );
    expect(written).not.toContain('fixture-key');
    expect(written).toContain('{sys.query}');
    expect(params.tools[0].params.api_key).toBe('fixture-key');
  });
});
