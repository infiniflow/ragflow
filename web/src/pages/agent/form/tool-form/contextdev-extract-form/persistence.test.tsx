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

import { TooltipProvider } from '@/components/ui/tooltip';
import en from '@/locales/en';
import { fireEvent, render, screen } from '@testing-library/react';
import i18n from 'i18next';
import { initReactI18next } from 'react-i18next';
import { NodeHandleId } from '../../../constant';
import { CanvasReadonlyContext } from '../../../context';
import useGraphStore from '../../../store';
import { embeddedApiKey } from '../../../utils/canvas-checklist/api-key';
import { clearSensitiveFields } from '../../../utils/clear-sensitive-fields';
import {
  dslToGraph,
  graphToDsl,
  importDsl,
  initialEmptyDsl,
} from '../../../utils/dsl-bridge';
import { installResizeObserverStub } from '../../form-test-mocks';
import ContextDevExtractToolForm from './index';

jest.mock('../../../hooks/use-agent-tool-initial-values', () => ({
  useAgentToolInitialValues: () => ({ initializeAgentToolValues: () => ({}) }),
}));

const AgentId = 'Agent:1';
const ToolNodeId = 'Tool:1';
const ReaderId = 'reader-1';
const PageUrl = 'https://example.org/article';
const SiblingOverride = {
  component_name: 'ScrapeDoExtract',
  api_key: 'fixture-sibling',
  render: true,
};
const ReaderTool = {
  id: ReaderId,
  name: 'Page reader',
  component_name: 'ContextDevExtract',
  params: { url: PageUrl },
};

beforeAll(async () => {
  installResizeObserverStub();
  await i18n.use(initReactI18next).init({ lng: 'en', resources: { en } });
});

function load(
  reader: Record<string, unknown>,
  toolParams?: Record<string, unknown>,
  exported = false,
) {
  const dsl = {
    graph: {
      nodes: [
        {
          id: AgentId,
          position: { x: 0, y: 0 },
          data: {
            label: 'Agent',
            form: {
              tools: [
                reader,
                {
                  id: 'sibling-1',
                  component_name: 'ScrapeDoExtract',
                  function_name: 'SiblingReader',
                },
              ],
              tool_params: toolParams,
            },
          },
        },
        { id: ToolNodeId, position: { x: 0, y: 200 }, data: { label: 'Tool' } },
      ],
      edges: [
        {
          id: 'edge-1',
          source: AgentId,
          target: ToolNodeId,
          sourceHandle: NodeHandleId.Tool,
        },
      ],
    },
  };
  useGraphStore.setState({
    ...dslToGraph(importDsl(exported ? clearSensitiveFields(dsl) : dsl, true)),
    clickedNodeId: ToolNodeId,
    clickedToolId: ReaderId,
  });
}

function renderSettings(readOnly = false) {
  return render(
    <CanvasReadonlyContext.Provider value={readOnly}>
      <TooltipProvider>
        <ContextDevExtractToolForm />
      </TooltipProvider>
    </CanvasReadonlyContext.Provider>,
  );
}

function save() {
  const { nodes, edges } = useGraphStore.getState();
  return graphToDsl(nodes, edges, initialEmptyDsl(true));
}

function reloadFromWire(serialized: string) {
  useGraphStore.setState(dslToGraph(JSON.parse(serialized)));
}

function settings() {
  return useGraphStore.getState().getNode(AgentId)!.data.form!;
}

function editKey(value: string) {
  fireEvent.change(screen.getByLabelText('flow.apiKey'), { target: { value } });
}

it('persists an edited Context.dev key through export import and save reload', () => {
  const keyName = ' ContextDev_Extract ';
  const reader = {
    ...ReaderTool,
    component_name: 'CustomReader',
    params: { function_name: 'contextdev_extract', api_key: 'fixture-inline' },
  };
  load(
    reader,
    {
      [keyName]: { api_key: 'fixture-scrubbed', url: PageUrl },
      siblingreader: SiblingOverride,
    },
    true,
  );
  const view = renderSettings();
  const field = screen.getByLabelText('flow.apiKey');
  expect(field).toHaveAttribute('type', 'password');
  expect(field).toHaveValue('');
  const untouched = settings();
  expect(untouched.tool_params[keyName].api_key).toBe('');

  editKey('fixture-replacement');
  const saved = save();
  const wireParams = saved.components[AgentId].obj.params;
  expect(wireParams.tool_params).toEqual({
    [keyName]: { api_key: 'fixture-replacement', url: PageUrl },
    siblingreader: { ...SiblingOverride, api_key: '' },
  });
  expect(settings().tools).toEqual(untouched.tools);
  expect(
    embeddedApiKey(
      settings().tools[0],
      settings().tool_params,
      settings().tools,
    ),
  ).toBe('fixture-replacement');
  const download = JSON.stringify(clearSensitiveFields(saved));
  expect(download).not.toContain('fixture-replacement');
  expect(download).toContain(PageUrl);

  view.unmount();
  reloadFromWire(JSON.stringify(saved));
  renderSettings();
  expect(screen.getByLabelText('flow.apiKey')).toHaveValue(
    'fixture-replacement',
  );
});

it('edits the effective canonical override and clears it when the input returns to its initial value', () => {
  load(ReaderTool, {
    contextdev_extract: { api_key: '', url: PageUrl },
    contextdevextract: { api_key: 'fixture-shadowed' },
    siblingreader: SiblingOverride,
  });
  renderSettings();
  expect(screen.getByLabelText('flow.apiKey')).toHaveValue('');
  editKey('fixture-temporary');
  expect(settings().tool_params.contextdev_extract.api_key).toBe(
    'fixture-temporary',
  );
  editKey('');
  expect(settings().tool_params).toEqual({
    contextdev_extract: { api_key: '', url: PageUrl },
    contextdevextract: { api_key: 'fixture-shadowed' },
    siblingreader: SiblingOverride,
  });
});

it('loads the effective override key instead of a stale inline key', () => {
  load(
    { ...ReaderTool, params: { api_key: 'fixture-stale' } },
    {
      contextdevextract: { api_key: 'fixture-current', url: PageUrl },
    },
  );
  const before = settings();
  renderSettings();
  expect(screen.getByLabelText('flow.apiKey')).toHaveValue('fixture-current');
  expect(settings()).toBe(before);
});

it('edits and clears an inline-only Context.dev key without creating overrides', () => {
  load(ReaderTool);
  const view = renderSettings();
  editKey('fixture-inline-only');
  expect(settings().tools[0].params).toEqual({
    api_key: 'fixture-inline-only',
    url: PageUrl,
  });
  expect(settings().tool_params).toBeUndefined();
  view.unmount();
  const saved = save();
  reloadFromWire(JSON.stringify(saved));
  renderSettings();
  expect(screen.getByLabelText('flow.apiKey')).toHaveValue(
    'fixture-inline-only',
  );
  editKey('');
  expect(settings().tools[0].params).toEqual({ api_key: '', url: PageUrl });
});

it('does not write Context.dev settings on a read-only canvas', () => {
  load(ReaderTool, { contextdevextract: { api_key: '', url: PageUrl } });
  const before = settings();
  renderSettings(true);
  editKey('fixture-not-written');
  expect(settings()).toBe(before);
});

it('never writes a Context.dev key into an override for a different provider', () => {
  const foreignOverride = {
    component_name: 'Wikipedia',
    api_key: 'fixture-foreign',
  };
  load(ReaderTool, { contextdevextract: foreignOverride });
  renderSettings();
  expect(screen.getByLabelText('flow.apiKey')).toHaveValue('');
  editKey('fixture-not-for-wikipedia');
  expect(settings().tool_params.contextdevextract).toEqual(foreignOverride);
});
