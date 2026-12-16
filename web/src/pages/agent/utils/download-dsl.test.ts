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
});
