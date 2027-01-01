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

jest.mock('@/constants/agent', () => ({
  Operator: {
    TavilySearch: 'TavilySearch',
    TavilyExtract: 'TavilyExtract',
    Google: 'Google',
    KeenableSearch: 'KeenableSearch',
    YouComSearch: 'YouComSearch',
    PerplexitySearch: 'PerplexitySearch',
    SofyaSearch: 'SofyaSearch',
    BGPT: 'Bing',
    QueritContents: 'QueritContents',
    QueritSearch: 'QueritSearch',
    Search1APISearch: 'Search1APISearch',
    Search1APICrawl: 'Search1APICrawl',
    SearchApiSearch: 'SearchApiSearch',
    TinyFishSearch: 'TinyFishSearch',
    OctenSearch: 'OctenSearch',
    ExaSearch: 'ExaSearch',
    GainflowSearch: 'GainflowSearch',
    Begin: 'Begin',
    Agent: 'Agent',
    Retrieval: 'Retrieval',
    SpecStreamSearch: 'SpecStreamSearch',
    SpecStreamExtract: 'SpecStreamExtract',
    OneCLIRequest: 'OneCLIRequest',
  },
  AgentDialogueMode: { Webhook: 'Webhook' },
}));

import { AgentDialogueMode, Operator } from '@/constants/agent';
import { clearSensitiveFields } from './clear-sensitive-fields';

describe('clearSensitiveFields', () => {
  it('clears a Querit API key without removing non-sensitive params', () => {
    const dsl = {
      tools: [
        {
          component_name: Operator.QueritSearch,
          params: {
            api_key: 'querit-secret',
            count: 5,
            chunks_per_doc: 2,
            site_include: ['docs.example.com'],
          },
        },
      ],
    };

    expect(clearSensitiveFields(dsl)).toEqual({
      tools: [
        {
          component_name: Operator.QueritSearch,
          params: {
            api_key: '',
            count: 5,
            chunks_per_doc: 2,
            site_include: ['docs.example.com'],
          },
        },
      ],
    });
    expect(dsl.tools[0].params.api_key).toBe('querit-secret');
  });

  it.each([
    'querit',
    'querit_contents',
    'queritcontents',
    'querit_search',
    'queritsearch',
  ])('clears a Querit API key for the %s registry alias', (componentName) => {
    const dsl = {
      tools: [
        {
          component_name: componentName,
          params: {
            api_key: 'querit-secret',
            count: 5,
          },
        },
      ],
    };

    const sanitized = clearSensitiveFields(dsl);

    expect(sanitized.tools[0].params.api_key).toBe('');
    expect(sanitized.tools[0].params.count).toBe(5);
    expect(dsl.tools[0].params.api_key).toBe('querit-secret');
  });

  it('clears a standalone Querit Canvas key from graph and components', () => {
    const dsl = {
      graph: {
        nodes: [
          {
            data: {
              label: Operator.QueritSearch,
              form: {
                api_key: 'graph-secret',
                count: 5,
              },
            },
          },
        ],
      },
      components: {
        querit: {
          obj: {
            component_name: Operator.QueritSearch,
            params: {
              api_key: 'component-secret',
              count: 5,
            },
          },
        },
      },
    };

    const sanitized = clearSensitiveFields(dsl);

    expect(sanitized.graph.nodes[0].data.form.api_key).toBe('');
    expect(sanitized.graph.nodes[0].data.form.count).toBe(5);
    expect(sanitized.components.querit.obj.params.api_key).toBe('');
    expect(sanitized.components.querit.obj.params.count).toBe(5);
    expect(dsl.graph.nodes[0].data.form.api_key).toBe('graph-secret');
    expect(dsl.components.querit.obj.params.api_key).toBe('component-secret');
  });

  it('clears a You.com key from a canvas node and from a tool record', () => {
    const dsl = {
      graph: {
        nodes: [
          {
            data: {
              label: Operator.YouComSearch,
              form: {
                api_key: 'ydc-graph-secret',
                freshness: 'week',
              },
            },
          },
        ],
      },
      tools: [
        {
          component_name: Operator.YouComSearch,
          params: {
            api_key: 'ydc-tool-secret',
            top_n: 10,
          },
        },
      ],
    };

    const sanitized = clearSensitiveFields(dsl);

    expect(sanitized.graph.nodes[0].data.form.api_key).toBe('');
    expect(sanitized.graph.nodes[0].data.form.freshness).toBe('week');
    expect(sanitized.tools[0].params.api_key).toBe('');
    expect(sanitized.tools[0].params.top_n).toBe(10);
    expect(dsl.graph.nodes[0].data.form.api_key).toBe('ydc-graph-secret');
    expect(dsl.tools[0].params.api_key).toBe('ydc-tool-secret');
  });

  it('clears a Sofya key from a canvas node and from a tool record', () => {
    const dsl = {
      graph: {
        nodes: [
          {
            data: {
              label: Operator.SofyaSearch,
              form: {
                api_key: 'sofya-graph-secret',
                search_depth: 'basic',
              },
            },
          },
        ],
      },
      tools: [
        {
          component_name: Operator.SofyaSearch,
          params: {
            api_key: 'sofya-tool-secret',
            top_n: 10,
          },
        },
      ],
    };

    const sanitized = clearSensitiveFields(dsl);

    expect(sanitized.graph.nodes[0].data.form.api_key).toBe('');
    expect(sanitized.graph.nodes[0].data.form.search_depth).toBe('basic');
    expect(sanitized.tools[0].params.api_key).toBe('');
    expect(sanitized.tools[0].params.top_n).toBe(10);
    expect(dsl.graph.nodes[0].data.form.api_key).toBe('sofya-graph-secret');
    expect(dsl.tools[0].params.api_key).toBe('sofya-tool-secret');
  });

  it.each([
    'Search1APISearch',
    'Search1APICrawl',
    'search1apisearch',
    'search1apicrawl',
    'search1api',
    'search1api_crawl',
  ])(
    'clears a %s key from a canvas node and from a tool record',
    (operator) => {
      const dsl = {
        graph: {
          nodes: [
            {
              data: {
                label: operator,
                form: {
                  api_key: 'search1api-graph-secret',
                  channel: 'news',
                },
              },
            },
          ],
        },
        tools: [
          {
            component_name: operator,
            params: {
              api_key: 'search1api-tool-secret',
              search_service: 'reuters',
            },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.graph.nodes[0].data.form.api_key).toBe('');
      expect(sanitized.graph.nodes[0].data.form.channel).toBe('news');
      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.search_service).toBe('reuters');
      expect(dsl.graph.nodes[0].data.form.api_key).toBe(
        'search1api-graph-secret',
      );
      expect(dsl.tools[0].params.api_key).toBe('search1api-tool-secret');
    },
  );

  it.each([
    'SearchApiSearch',
    'searchapisearch',
    'searchapi',
    'searchapi_search',
  ])(
    'clears a %s key from a canvas node and from a tool record',
    (operator) => {
      const dsl = {
        graph: {
          nodes: [
            {
              data: {
                label: operator,
                form: {
                  api_key: 'searchapi-graph-secret',
                  top_n: 5,
                },
              },
            },
          ],
        },
        tools: [
          {
            component_name: operator,
            params: {
              api_key: 'searchapi-tool-secret',
              top_n: 5,
            },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.graph.nodes[0].data.form.api_key).toBe('');
      expect(sanitized.graph.nodes[0].data.form.top_n).toBe(5);
      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(dsl.graph.nodes[0].data.form.api_key).toBe(
        'searchapi-graph-secret',
      );
      expect(dsl.tools[0].params.api_key).toBe('searchapi-tool-secret');
    },
  );

  it.each([
    ['tool_name', { tool_name: 'SearchApiSearch' }],
    ['name', { name: 'searchapi_search' }],
    [
      'blank component_name then tool_name',
      { component_name: '', tool_name: 'SearchApiSearch' },
    ],
  ])(
    'clears a SearchApi tool record named through %s, like the backend resolves it',
    (_label, discriminator) => {
      const dsl = {
        tools: [
          {
            ...discriminator,
            params: { api_key: 'searchapi-tool-secret', top_n: 5 },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(dsl.tools[0].params.api_key).toBe('searchapi-tool-secret');
    },
  );

  it.each(['ExaSearch', 'exasearch', 'exa', 'exa_search', ' ExaSearch '])(
    'clears a %s key from a canvas node and from a tool record',
    (operator) => {
      const dsl = {
        graph: {
          nodes: [
            {
              data: {
                label: operator,
                form: {
                  api_key: 'exa-graph-secret',
                  include_domains: ['ragflow.io'],
                  top_n: 5,
                },
              },
            },
          ],
        },
        tools: [
          {
            component_name: operator,
            params: {
              api_key: 'exa-tool-secret',
              include_domains: ['ragflow.io'],
              top_n: 5,
            },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.graph.nodes[0].data.form.api_key).toBe('');
      expect(sanitized.graph.nodes[0].data.form.include_domains).toEqual([
        'ragflow.io',
      ]);
      expect(sanitized.graph.nodes[0].data.form.top_n).toBe(5);
      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(dsl.graph.nodes[0].data.form.api_key).toBe('exa-graph-secret');
      expect(dsl.tools[0].params.api_key).toBe('exa-tool-secret');
    },
  );

  it.each([
    ['tool_name', { tool_name: 'ExaSearch' }],
    ['name', { name: 'exa_search' }],
    [
      'blank component_name then tool_name',
      { component_name: '', tool_name: 'ExaSearch' },
    ],
  ])(
    'clears an Exa tool record named through %s, like the backend resolves it',
    (_label, discriminator) => {
      const dsl = {
        tools: [
          {
            ...discriminator,
            params: { api_key: 'exa-tool-secret', top_n: 5 },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(dsl.tools[0].params.api_key).toBe('exa-tool-secret');
    },
  );

  it('clears nested credentials when a sub-Agent is named exa', () => {
    const agent = {
      component_name: 'Agent',
      function_name: 'exa',
      params: {
        api_key: 'model-secret',
        tools: [
          {
            component_name: 'TinyFishSearch',
            params: { api_key: 'child-secret' },
          },
        ],
      },
    };
    const { params } = clearSensitiveFields(agent);
    expect(params.api_key).toBe('');
    expect(params.tools[0].params.api_key).toBe('');
  });

  it('clears Exa keys in tool_params, including custom function names', () => {
    const dsl = {
      tools: ['exa', { component_name: 'ExaSearch', function_name: 'lookup' }],
      tool_params: {
        exa: { api_key: 'secret', top_n: 3 },
        lookup: { api_key: 'secret' },
      },
    };

    expect(clearSensitiveFields(dsl).tool_params).toEqual({
      exa: { api_key: '', top_n: 3 },
      lookup: { api_key: '' },
    });
    expect(dsl.tool_params.exa.api_key).toBe('secret');
  });

  it('falls back to the Exa tool name for unregistered tool_params components', () => {
    const dsl = {
      tools: ['exa', { component_name: 'ExaSearch', function_name: 'lookup' }],
      tool_params: {
        exa: { component_name: 'Agent', api_key: 'secret', top_n: 3 },
        lookup: { component_name: 'CustomSearch', api_key: 'secret' },
        exa_search: { component_name: 'Retrieval', api_key: 'other' },
      },
    };

    expect(clearSensitiveFields(dsl).tool_params).toEqual({
      exa: { component_name: 'Agent', api_key: '', top_n: 3 },
      lookup: { component_name: 'CustomSearch', api_key: '' },
      exa_search: { component_name: 'Retrieval', api_key: 'other' },
    });
    expect(dsl.tool_params.exa.api_key).toBe('secret');
  });

  it('uses the Exa function name only when the component is unregistered', () => {
    const tools = [
      {
        component_name: 'CustomSearch',
        function_name: 'exa',
        params: { api_key: 'secret' },
      },
      {
        component_name: 'CustomSearch',
        params: { function_name: 'exa_search', api_key: 'secret' },
      },
      {
        component_name: 'Retrieval',
        function_name: 'exa',
        params: { api_key: 'other' },
      },
    ];

    expect(
      clearSensitiveFields(tools).map((tool) => tool.params.api_key),
    ).toEqual(['', '', 'other']);
  });

  it.each([
    'ScrapeDoExtract',
    'scrapedoextract',
    'scrapedo_extract',
    ' ScrapeDoExtract ',
  ])(
    'clears a %s key from a canvas node and from a tool record',
    (operator) => {
      const dsl = {
        graph: {
          nodes: [
            {
              data: {
                label: operator,
                form: { api_key: 'scrapedo-graph-secret', render: true },
              },
            },
          ],
        },
        tools: [
          {
            component_name: operator,
            params: { api_key: 'scrapedo-tool-secret', super: true },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.graph.nodes[0].data.form).toEqual({
        api_key: '',
        render: true,
      });
      expect(sanitized.tools[0].params).toEqual({ api_key: '', super: true });
      expect(JSON.stringify(sanitized)).not.toContain('secret');
      expect(dsl.tools[0].params.api_key).toBe('scrapedo-tool-secret');
    },
  );

  it.each([
    ['tool_name', { tool_name: 'ScrapeDoExtract' }],
    ['name', { name: 'scrapedo_extract' }],
    [
      'function_name of an unregistered component',
      { component_name: 'CustomReader', function_name: 'scrapedo_extract' },
    ],
    [
      'function_name of a record whose tool_name is Agent',
      { tool_name: 'Agent', function_name: 'scrapedo_extract' },
    ],
    [
      'function_name of a record whose name is Agent',
      { name: 'Agent', function_name: 'scrapedo_extract' },
    ],
  ])('clears a Scrape.do tool record named through %s', (_label, record) => {
    const dsl = { tools: [{ ...record, params: { api_key: 'secret' } }] };

    expect(clearSensitiveFields(dsl).tools[0].params.api_key).toBe('');
  });

  it('clears Scrape.do keys in tool_params, including custom function names', () => {
    const dsl = {
      tools: [
        'scrapedo_extract',
        { component_name: 'ScrapeDoExtract', function_name: 'read_page' },
      ],
      tool_params: {
        scrapedo_extract: { api_key: 'secret', render: true },
        read_page: { api_key: 'secret' },
      },
    };

    expect(clearSensitiveFields(dsl).tool_params).toEqual({
      scrapedo_extract: { api_key: '', render: true },
      read_page: { api_key: '' },
    });
  });

  it.each([
    'GainflowSearch',
    'gainflowsearch',
    'gainflow',
    'gainflow_search',
    ' GainflowSearch ',
  ])(
    'clears a %s key from a canvas node and from a tool record',
    (operator) => {
      const dsl = {
        graph: {
          nodes: [
            {
              data: {
                label: operator,
                form: {
                  api_key: 'gainflow-graph-secret',
                  top_n: 5,
                },
              },
            },
          ],
        },
        tools: [
          {
            component_name: operator,
            params: {
              api_key: 'gainflow-tool-secret',
              top_n: 5,
            },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.graph.nodes[0].data.form.api_key).toBe('');
      expect(sanitized.graph.nodes[0].data.form.top_n).toBe(5);
      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(dsl.graph.nodes[0].data.form.api_key).toBe(
        'gainflow-graph-secret',
      );
      expect(dsl.tools[0].params.api_key).toBe('gainflow-tool-secret');
    },
  );

  it.each([
    ['tool_name', { tool_name: 'GainflowSearch' }],
    ['name', { name: 'gainflow_search' }],
    [
      'blank component_name then tool_name',
      { component_name: '', tool_name: 'GainflowSearch' },
    ],
  ])(
    'clears an Gainflow tool record named through %s, like the backend resolves it',
    (_label, discriminator) => {
      const dsl = {
        tools: [
          {
            ...discriminator,
            params: { api_key: 'gainflow-tool-secret', top_n: 5 },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(dsl.tools[0].params.api_key).toBe('gainflow-tool-secret');
    },
  );

  it('clears nested credentials when a sub-Agent is named gainflow', () => {
    const agent = {
      component_name: 'Agent',
      function_name: 'gainflow',
      params: {
        api_key: 'model-secret',
        tools: [
          {
            component_name: 'TinyFishSearch',
            params: { api_key: 'child-secret' },
          },
        ],
      },
    };
    const { params } = clearSensitiveFields(agent);
    expect(params.api_key).toBe('');
    expect(params.tools[0].params.api_key).toBe('');
  });

  // The backend takes only `component_name` as the sub-Agent marker, so these
  // records build the tool their function name selects.
  it.each([
    ['exa', { tool_name: 'Agent' }],
    ['exa', { component_name: ' ', name: 'agent' }],
    ['gainflow', { tool_name: 'Agent' }],
    ['gainflow', { component_name: ' ', name: 'agent' }],
    ['serpwiz', { tool_name: 'Agent' }],
    ['onecli', { tool_name: 'Agent' }],
    ['tinyfish', { tool_name: 'Agent' }],
  ])('clears the %s key when the record is named by %j', (tool, names) => {
    const dsl = {
      tools: [
        {
          ...names,
          function_name: tool,
          params: { api_key: 'secret', top_n: 5 },
        },
      ],
    };

    expect(clearSensitiveFields(dsl).tools[0].params).toEqual({
      api_key: '',
      top_n: 5,
    });
    expect(dsl.tools[0].params.api_key).toBe('secret');
  });

  it.each(['exa', 'gainflow', 'serpwiz', 'tinyfish'])(
    'clears the %s key and the keys nested below it',
    (tool) => {
      const dsl = {
        tools: [
          {
            tool_name: 'Agent',
            function_name: tool,
            params: {
              api_key: 'secret',
              tools: [
                {
                  component_name: 'TavilySearch',
                  params: { api_key: 'nested-secret' },
                },
              ],
            },
          },
        ],
      };

      const { params } = clearSensitiveFields(dsl).tools[0];
      expect(params.api_key).toBe('');
      expect(params.tools[0].params.api_key).toBe('');
    },
  );

  it('clears a tool key next to a property literally named params.api_key', () => {
    const tool = {
      component_name: 'ExaSearch',
      'params.api_key': 'literal',
      params: { api_key: 'secret', top_n: 5 },
    };

    expect(clearSensitiveFields(tool).params).toEqual({
      api_key: '',
      top_n: 5,
    });
  });

  it('clears Gainflow keys in tool_params, including custom function names', () => {
    const dsl = {
      tools: [
        'gainflow',
        { component_name: 'GainflowSearch', function_name: 'lookup' },
      ],
      tool_params: {
        gainflow: { api_key: 'secret', top_n: 3 },
        lookup: { api_key: 'secret' },
      },
    };

    expect(clearSensitiveFields(dsl).tool_params).toEqual({
      gainflow: { api_key: '', top_n: 3 },
      lookup: { api_key: '' },
    });
    expect(dsl.tool_params.gainflow.api_key).toBe('secret');
  });

  it('falls back to the Gainflow tool name for unregistered tool_params components', () => {
    const dsl = {
      tools: [
        'gainflow',
        { component_name: 'GainflowSearch', function_name: 'lookup' },
      ],
      tool_params: {
        gainflow: { component_name: 'Agent', api_key: 'secret', top_n: 3 },
        lookup: { component_name: 'CustomSearch', api_key: 'secret' },
        gainflow_search: { component_name: 'Retrieval', api_key: 'other' },
      },
    };

    expect(clearSensitiveFields(dsl).tool_params).toEqual({
      gainflow: { component_name: 'Agent', api_key: '', top_n: 3 },
      lookup: { component_name: 'CustomSearch', api_key: '' },
      gainflow_search: { component_name: 'Retrieval', api_key: 'other' },
    });
    expect(dsl.tool_params.gainflow.api_key).toBe('secret');
  });

  it('uses the Gainflow function name only when the component is unregistered', () => {
    const tools = [
      {
        component_name: 'CustomSearch',
        function_name: 'gainflow',
        params: { api_key: 'secret' },
      },
      {
        component_name: 'CustomSearch',
        params: { function_name: 'gainflow_search', api_key: 'secret' },
      },
      {
        component_name: 'Retrieval',
        function_name: 'gainflow',
        params: { api_key: 'other' },
      },
    ];

    expect(
      clearSensitiveFields(tools).map((tool) => tool.params.api_key),
    ).toEqual(['', '', 'other']);
  });

  it('clears SerpWiz credentials across canvas nodes, tools, and tool_params without mutating input', () => {
    const original = {
      node: {
        data: {
          label: 'SerpWizSearch',
          form: { api_key: 'sw-node', top_n: 10 },
        },
      },
      tools: [
        'serpwiz',
        {
          component_name: 'SerpWizSearch',
          function_name: 'google_alt',
          params: { api_key: 'sw-tool', top_n: 5 },
        },
      ],
      tool_params: {
        serpwiz: { api_key: 'sw-param', top_n: 5 },
        google_alt: { api_key: 'sw-alias' },
      },
    };

    const result = clearSensitiveFields(original);
    expect(result.node.data.form).toEqual({ api_key: '', top_n: 10 });
    expect((result.tools[1] as any).params).toEqual({ api_key: '', top_n: 5 });
    expect(result.tool_params).toEqual({
      serpwiz: { api_key: '', top_n: 5 },
      google_alt: { api_key: '' },
    });
    expect(original.node.data.form.api_key).toBe('sw-node');
  });

  it('clears Automatio credentials from canvas nodes, tools, and tool_params', () => {
    const original = {
      node: {
        data: { label: 'AutomatioSearch', form: { api_key: 'am-node' } },
      },
      tools: [
        'automatio',
        {
          component_name: 'AutomatioSearch',
          function_name: 'web_lookup',
          params: { api_key: 'am-tool', top_n: 5 },
        },
      ],
      tool_params: {
        automatio: { api_key: 'am-param' },
        web_lookup: { api_key: 'am-alias' },
      },
    };

    const result = clearSensitiveFields(original);
    expect(result.node.data.form).toEqual({ api_key: '' });
    expect((result.tools[1] as any).params).toEqual({ api_key: '', top_n: 5 });
    expect(result.tool_params).toEqual({
      automatio: { api_key: '' },
      web_lookup: { api_key: '' },
    });
    expect(original.node.data.form.api_key).toBe('am-node');
  });

  it('keeps the key of a tool that only mentions Exa in its domains', () => {
    const dsl = {
      tools: [
        {
          component_name: 'SomeOtherTool',
          params: { api_key: 'other-secret', include_domains: ['exa.ai'] },
        },
      ],
    };

    expect(clearSensitiveFields(dsl).tools[0].params.api_key).toBe(
      'other-secret',
    );
  });

  it.each([
    'OctenSearch',
    'octensearch',
    'octen',
    'octen_search',
    ' OctenSearch ',
  ])(
    'clears a %s key from a canvas node and from a tool record',
    (operator) => {
      const dsl = {
        graph: {
          nodes: [
            {
              data: {
                label: operator,
                form: {
                  api_key: 'octen-graph-secret',
                  top_n: 5,
                },
              },
            },
          ],
        },
        tools: [
          {
            component_name: operator,
            params: {
              api_key: 'octen-tool-secret',
              top_n: 5,
            },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.graph.nodes[0].data.form.api_key).toBe('');
      expect(sanitized.graph.nodes[0].data.form.top_n).toBe(5);
      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(dsl.graph.nodes[0].data.form.api_key).toBe('octen-graph-secret');
      expect(dsl.tools[0].params.api_key).toBe('octen-tool-secret');
    },
  );

  it.each([
    ['tool_name', { tool_name: 'OctenSearch' }],
    ['name', { name: 'octen_search' }],
    [
      'blank component_name then tool_name',
      { component_name: '', tool_name: 'OctenSearch' },
    ],
  ])(
    'clears an Octen tool record named through %s, like the backend resolves it',
    (_label, discriminator) => {
      const dsl = {
        tools: [
          {
            ...discriminator,
            params: { api_key: 'octen-tool-secret', top_n: 5 },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(dsl.tools[0].params.api_key).toBe('octen-tool-secret');
    },
  );

  it.each([
    'TinyFishSearch',
    'tinyfishsearch',
    'tinyfish',
    'tinyfish_search',
    ' TinyFishSearch ',
  ])(
    'clears a %s key from a canvas node and from a tool record',
    (operator) => {
      const dsl = {
        graph: {
          nodes: [
            {
              data: {
                label: operator,
                form: {
                  api_key: 'tinyfish-graph-secret',
                  top_n: 5,
                },
              },
            },
          ],
        },
        tools: [
          {
            component_name: operator,
            params: {
              api_key: 'tinyfish-tool-secret',
              top_n: 5,
            },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.graph.nodes[0].data.form.api_key).toBe('');
      expect(sanitized.graph.nodes[0].data.form.top_n).toBe(5);
      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(dsl.graph.nodes[0].data.form.api_key).toBe(
        'tinyfish-graph-secret',
      );
      expect(dsl.tools[0].params.api_key).toBe('tinyfish-tool-secret');
    },
  );

  it.each([
    ['tool_name', { tool_name: 'TinyFishSearch' }],
    ['name', { name: 'tinyfish_search' }],
    [
      'blank component_name then tool_name',
      { component_name: '', tool_name: 'TinyFishSearch' },
    ],
  ])(
    'clears a TinyFish tool record named through %s, like the backend resolves it',
    (_label, discriminator) => {
      const dsl = {
        tools: [
          {
            ...discriminator,
            params: { api_key: 'tinyfish-tool-secret', top_n: 5 },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(dsl.tools[0].params.api_key).toBe('tinyfish-tool-secret');
    },
  );

  it.each([
    ['top-level function_name', { function_name: 'tinyfish' }, {}],
    ['params.function_name', {}, { function_name: 'tinyfish_search' }],
  ])(
    'clears an unregistered component that builds TinyFish through %s',
    (_label, topLevel, extraParams) => {
      const dsl = {
        tools: [
          {
            component_name: 'CustomSearch',
            ...topLevel,
            params: {
              api_key: 'tinyfish-tool-secret',
              top_n: 5,
              ...extraParams,
            },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(dsl.tools[0].params.api_key).toBe('tinyfish-tool-secret');
    },
  );

  it('clears a OneCLI session token from an Agent tool and keeps the API address', () => {
    const tool = (componentName: string) => ({
      component_name: componentName,
      name: 'OneCLI',
      params: {
        api_key: 'oc_agent_session-token',
        api_url: 'https://onecli.example.test',
      },
    });
    const dsl = {
      graph: {
        nodes: [
          {
            data: {
              label: 'Agent',
              form: { tools: [tool('OneCLIRequest'), tool('onecli_request')] },
            },
          },
        ],
      },
      components: {
        'Agent:0': {
          obj: {
            component_name: 'Agent',
            params: { tools: [tool('OneCLIRequest'), tool(' onecli ')] },
          },
        },
      },
    };

    const sanitized = clearSensitiveFields(dsl);

    for (const sanitizedTool of [
      ...sanitized.graph.nodes[0].data.form.tools,
      ...sanitized.components['Agent:0'].obj.params.tools,
    ]) {
      expect(sanitizedTool.params).toEqual({
        api_key: '',
        api_url: 'https://onecli.example.test',
      });
    }
    expect(JSON.stringify(sanitized)).not.toContain('oc_agent_');
    expect(dsl.graph.nodes[0].data.form.tools[0].params.api_key).toBe(
      'oc_agent_session-token',
    );
  });

  it('clears a OneCLI session token built by function_name or kept in tool_params', () => {
    const dsl = {
      tools: [
        {
          component_name: 'CustomCall',
          function_name: 'onecli',
          params: { api_key: 'oc_agent_via-function-name' },
        },
        { component_name: 'OneCLIRequest', function_name: 'api_call' },
        {
          component_name: 'Retrieval',
          function_name: 'onecli',
          params: { api_key: 'retrieval-setting' },
        },
        'kb_lookup',
        'crm_call',
      ],
      tool_params: {
        onecli: { api_key: 'oc_agent_alias-keyed' },
        api_call: { api_key: 'oc_agent_named' },
        crm_call: {
          component_name: 'OneCLIRequest',
          api_key: 'oc_agent_direct',
        },
        kb_lookup: { component_name: 'Retrieval', api_key: 'kept-setting' },
        tinyfish: { api_key: 'tinyfish-secret' },
      },
    };

    const sanitized = clearSensitiveFields(dsl) as any;

    expect(sanitized.tools[0].params.api_key).toBe('');
    expect(sanitized.tools[2].params.api_key).toBe('retrieval-setting');
    expect(sanitized.tool_params.onecli.api_key).toBe('');
    expect(sanitized.tool_params.api_call.api_key).toBe('');
    expect(sanitized.tool_params.crm_call).toEqual({
      component_name: 'OneCLIRequest',
      api_key: '',
    });
    expect(sanitized.tool_params.kb_lookup.api_key).toBe('kept-setting');
    // Both owners of tool_params secrets are cleared in one pass.
    expect(sanitized.tool_params.tinyfish.api_key).toBe('');
    expect(JSON.stringify(sanitized)).not.toContain('oc_agent_');
  });

  it('clears a tool_params token when the entry carries a misleading name', () => {
    // BuildByName reads only component_name from these params, so `name` and
    // `tool_name` do not change which tool the key builds.
    const dsl = {
      tools: ['onecli', 'tinyfish'],
      tool_params: {
        onecli: { name: 'perplexity', api_key: 'oc_agent_named-otherwise' },
        tinyfish: { tool_name: 'Retrieval', api_key: 'tinyfish-secret' },
      },
    };

    const sanitized = clearSensitiveFields(dsl) as any;

    expect(sanitized.tool_params.onecli).toEqual({
      name: 'perplexity',
      api_key: '',
    });
    expect(sanitized.tool_params.tinyfish.api_key).toBe('');
  });

  it('clears a UI operator without a Go tool that builds TinyFish by function_name', () => {
    const dsl = {
      tools: [
        {
          component_name: 'Bing',
          function_name: 'tinyfish',
          params: { api_key: 'tinyfish-via-bing' },
        },
      ],
    };

    expect(clearSensitiveFields(dsl).tools[0].params.api_key).toBe('');
  });

  it('clears a tool_params entry that names the TinyFish component itself', () => {
    const dsl = {
      tools: ['web_lookup', 'kb_lookup'],
      tool_params: {
        web_lookup: { component_name: 'TinyFishSearch', api_key: 'direct-key' },
        kb_lookup: { component_name: 'Retrieval', api_key: 'kept-setting' },
      },
    };

    const sanitized = clearSensitiveFields(dsl);

    expect(sanitized.tool_params.web_lookup).toEqual({
      component_name: 'TinyFishSearch',
      api_key: '',
    });
    expect(sanitized.tool_params.kb_lookup.api_key).toBe('kept-setting');
  });

  it('leaves a registered component named tinyfish by function_name alone', () => {
    const dsl = {
      tools: [
        {
          component_name: 'Retrieval',
          function_name: 'tinyfish',
          params: { api_key: 'retrieval-setting', kb_ids: ['kb-a'] },
        },
      ],
    };

    const sanitized = clearSensitiveFields(dsl);

    expect(sanitized.tools[0].params.api_key).toBe('retrieval-setting');
  });

  it('clears TinyFish keys an Agent supplies in tool_params', () => {
    const agentParams = () => ({
      tools: [
        { component_name: 'TinyFishSearch' },
        { component_name: 'TinyFishSearch', function_name: 'web_lookup' },
        { component_name: 'Retrieval', function_name: 'kb_lookup' },
      ],
      tool_params: {
        tinyfish: { api_key: 'alias-secret', top_n: 5 },
        web_lookup: { api_key: 'named-secret' },
        kb_lookup: { kb_ids: ['kb-a'] },
      },
    });
    const dsl = {
      graph: {
        nodes: [{ data: { label: 'Agent', form: agentParams() } }],
      },
      components: {
        'Agent:0': { obj: { component_name: 'Agent', params: agentParams() } },
      },
    };

    const sanitized = clearSensitiveFields(dsl);

    for (const params of [
      sanitized.graph.nodes[0].data.form,
      sanitized.components['Agent:0'].obj.params,
    ]) {
      expect(params.tool_params.tinyfish).toEqual({ api_key: '', top_n: 5 });
      expect(params.tool_params.web_lookup).toEqual({ api_key: '' });
      expect(params.tool_params.kb_lookup).toEqual({ kb_ids: ['kb-a'] });
    }
    expect(dsl.graph.nodes[0].data.form.tool_params.tinyfish.api_key).toBe(
      'alias-secret',
    );
  });

  it.each([
    'SpecStreamSearch',
    'SpecStreamExtract',
    'specstreamsearch',
    'specstreamextract',
    'specstream',
    'specstream_extract',
  ])(
    'clears a %s key from a canvas node and from a tool record',
    (operator) => {
      const dsl = {
        graph: {
          nodes: [
            {
              data: {
                label: operator,
                form: {
                  api_key: 'specstream-graph-secret',
                  top_n: 5,
                },
              },
            },
          ],
        },
        tools: [
          {
            component_name: operator,
            params: {
              api_key: 'specstream-tool-secret',
              top_n: 5,
            },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.graph.nodes[0].data.form.api_key).toBe('');
      expect(sanitized.graph.nodes[0].data.form.top_n).toBe(5);
      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(dsl.graph.nodes[0].data.form.api_key).toBe(
        'specstream-graph-secret',
      );
      expect(dsl.tools[0].params.api_key).toBe('specstream-tool-secret');
    },
  );

  it.each([
    ['tool_name', { tool_name: 'SpecStreamSearch' }],
    ['name', { name: 'specstream_extract' }],
    [
      'blank component_name then tool_name',
      { component_name: '', tool_name: 'SpecStreamSearch' },
    ],
    [
      'blank component_name and tool_name then name',
      { component_name: '  ', tool_name: '', name: 'specstream' },
    ],
  ])(
    'clears a SpecStream tool record named through %s, like the backend resolves it',
    (_label, discriminator) => {
      const dsl = {
        tools: [
          {
            ...discriminator,
            params: { api_key: 'specstream-tool-secret', top_n: 5 },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(dsl.tools[0].params.api_key).toBe('specstream-tool-secret');
    },
  );

  it.each([
    'PerplexitySearch',
    'perplexitysearch',
    'perplexity',
    'perplexity_search',
    ' PerplexitySearch ',
    ' perplexity ',
    '\tperplexity_search\n',
  ])(
    'clears a %s key from a canvas node, a tool record and a nested agent tool',
    (operator) => {
      const dsl = {
        graph: {
          nodes: [
            {
              data: {
                label: operator,
                form: {
                  api_key: 'pplx-graph-secret',
                  search_type: 'fast',
                },
              },
            },
          ],
        },
        tools: [
          {
            component_name: operator,
            params: {
              api_key: 'pplx-tool-secret',
              top_n: 5,
            },
          },
        ],
        components: {
          agent: {
            obj: {
              component_name: 'Agent',
              params: {
                tools: [
                  {
                    component_name: operator,
                    params: { api_key: 'pplx-nested-secret', country: 'US' },
                  },
                ],
              },
            },
          },
        },
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.graph.nodes[0].data.form.api_key).toBe('');
      expect(sanitized.graph.nodes[0].data.form.search_type).toBe('fast');
      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(
        sanitized.components.agent.obj.params.tools[0].params.api_key,
      ).toBe('');
      expect(
        sanitized.components.agent.obj.params.tools[0].params.country,
      ).toBe('US');
      expect(dsl.graph.nodes[0].data.form.api_key).toBe('pplx-graph-secret');
      expect(dsl.tools[0].params.api_key).toBe('pplx-tool-secret');
      expect(dsl.components.agent.obj.params.tools[0].params.api_key).toBe(
        'pplx-nested-secret',
      );
    },
  );

  it.each([
    ['tool_name', { tool_name: 'PerplexitySearch' }],
    ['name', { name: ' perplexity ' }],
    [
      'blank component_name then tool_name',
      { component_name: '', tool_name: 'perplexity_search' },
    ],
    [
      'blank component_name and tool_name then name',
      { component_name: '  ', tool_name: '', name: 'perplexitysearch' },
    ],
  ])(
    'clears a Perplexity tool record named through %s, like the backend resolves it',
    (_label, discriminator) => {
      const dsl = {
        tools: [
          {
            ...discriminator,
            params: { api_key: 'pplx-tool-secret', top_n: 5 },
          },
        ],
        components: {
          agent: {
            obj: {
              component_name: 'Agent',
              params: {
                tools: [
                  {
                    component_name: 'Agent',
                    params: {
                      tools: [
                        {
                          ...discriminator,
                          params: { api_key: 'pplx-nested-secret' },
                        },
                      ],
                    },
                  },
                ],
              },
            },
          },
        },
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(5);
      expect(
        sanitized.components.agent.obj.params.tools[0].params.tools[0].params
          .api_key,
      ).toBe('');
      expect(dsl.tools[0].params.api_key).toBe('pplx-tool-secret');
      expect(
        dsl.components.agent.obj.params.tools[0].params.tools[0].params.api_key,
      ).toBe('pplx-nested-secret');
    },
  );

  it('keeps the key when component_name names another tool even if name says Perplexity', () => {
    const dsl = {
      tools: [
        {
          component_name: 'Retrieval',
          name: 'perplexity',
          params: { api_key: 'not-a-perplexity-record' },
        },
      ],
    };

    expect(clearSensitiveFields(dsl)).toEqual(dsl);
  });

  it.each([
    'AnySearchSearch',
    'AnySearchDiscover',
    'anysearchsearch',
    'anysearchdiscover',
    'anysearch',
    'anysearch_search',
    'anysearch_discover',
  ])(
    'clears an %s key from a canvas node and from a tool record',
    (operator) => {
      const dsl = {
        graph: {
          nodes: [
            {
              data: {
                label: operator,
                form: {
                  api_key: 'anysearch-graph-secret',
                  zone: 'cn',
                },
              },
            },
          ],
        },
        tools: [
          {
            component_name: operator,
            params: {
              api_key: 'anysearch-tool-secret',
              language: 'zh-CN',
            },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.graph.nodes[0].data.form.api_key).toBe('');
      expect(sanitized.graph.nodes[0].data.form.zone).toBe('cn');
      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.language).toBe('zh-CN');
      expect(dsl.graph.nodes[0].data.form.api_key).toBe(
        'anysearch-graph-secret',
      );
      expect(dsl.tools[0].params.api_key).toBe('anysearch-tool-secret');
    },
  );

  it.each(['AnySearchExtract', 'anysearchextract', 'anysearch_extract'])(
    'clears an %s key from a canvas node and from a tool record',
    (operator) => {
      const dsl = {
        graph: {
          nodes: [
            {
              data: {
                label: operator,
                form: {
                  api_key: 'anysearch-graph-secret',
                  url: 'https://example.com',
                },
              },
            },
          ],
        },
        tools: [
          {
            component_name: operator,
            params: {
              api_key: 'anysearch-tool-secret',
            },
          },
        ],
      };

      const sanitized = clearSensitiveFields(dsl);

      expect(sanitized.graph.nodes[0].data.form.api_key).toBe('');
      expect(sanitized.graph.nodes[0].data.form.url).toBe(
        'https://example.com',
      );
      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(dsl.graph.nodes[0].data.form.api_key).toBe(
        'anysearch-graph-secret',
      );
      expect(dsl.tools[0].params.api_key).toBe('anysearch-tool-secret');
    },
  );

  it('does not change standalone graph export behavior for other tools', () => {
    const dsl = {
      graph: {
        nodes: [
          {
            data: {
              label: Operator.TavilySearch,
              form: {
                api_key: 'existing-tavily-key',
              },
            },
          },
        ],
      },
    };

    expect(clearSensitiveFields(dsl)).toEqual(dsl);
  });

  it('clears webhook authentication secrets from a begin node', () => {
    const dsl = {
      graph: {
        nodes: [
          {
            data: {
              label: Operator.Begin,
              form: {
                mode: AgentDialogueMode.Webhook,
                security: {
                  auth_type: 'basic',
                  token: {
                    token_header: 'X-Token',
                    token_value: 'token-secret',
                  },
                  basic_auth: { username: 'service', password: 'basic-secret' },
                  jwt: { secret: 'jwt-secret', issuer: 'ragflow' },
                  hmac: { header: 'X-Signature', secret: 'hmac-secret' },
                },
              },
            },
          },
        ],
      },
      components: {
        begin: {
          obj: {
            component_name: Operator.Begin,
            params: {
              mode: AgentDialogueMode.Webhook,
              security: {
                auth_type: 'token',
                token: { token_value: 'component-token-secret' },
              },
            },
          },
        },
      },
    };

    const sanitized = clearSensitiveFields(dsl);
    const security = sanitized.graph.nodes[0].data.form.security;

    expect(security.token.token_value).toBe('');
    expect(security.basic_auth.password).toBe('');
    expect(security.jwt.secret).toBe('');
    expect(security.hmac.secret).toBe('');
    expect(security.basic_auth.username).toBe('service');
    expect(security.token.token_header).toBe('X-Token');
    expect(
      sanitized.components.begin.obj.params.security.token.token_value,
    ).toBe('');
    expect(dsl.graph.nodes[0].data.form.security.token.token_value).toBe(
      'token-secret',
    );
    expect(dsl.components.begin.obj.params.security.token.token_value).toBe(
      'component-token-secret',
    );
  });
  it.each([
    ['tool_name', 'anysearch_search'],
    ['name', 'anysearch_search'],
    ['tool_name', 'anysearch_extract'],
    ['name', 'anysearch_extract'],
  ])(
    'clears AnySearch credentials identified by %s=%s in tool records',
    (field, toolName) => {
      const dsl = {
        tools: [
          {
            [field]: toolName,
            params: { api_key: 'local-test-secret', top_n: 3 },
          },
        ],
      };
      const sanitized = clearSensitiveFields(dsl);
      expect(sanitized.tools[0].params.api_key).toBe('');
      expect(sanitized.tools[0].params.top_n).toBe(3);
      expect(dsl.tools[0].params.api_key).toBe('local-test-secret');
    },
  );
});
