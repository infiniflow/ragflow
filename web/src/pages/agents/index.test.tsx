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

import { render, screen, fireEvent } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, useLocation } from 'react-router';
import { TooltipProvider } from '@/components/ui/tooltip';
import { AgentCategory } from '@/constants/agent';
import { AgentListItemType } from '@/interfaces/database/agent';
import { createInstance } from 'i18next';
import { I18nextProvider } from 'react-i18next';
import { EmptyCardType } from '@/components/empty/constant';
import { EmptyAppCard } from '@/components/empty/empty';
import en from '@/locales/en';
import fr from '@/locales/fr';
import Agents from './index';

// Fully isolate the agents list from the request/router/modal layers.
// The two list/builtin hooks are controlled per-test; every other hook the
// rendered subtree touches (AgentCard's dropdown/tag-editor, etc.) is stubbed
// to return an empty object so render never calls into real request code.
jest.mock(
  '@/hooks/use-agent-request',
  () =>
    new Proxy(
      {
        useFetchAgentListByPage: jest.fn(),
        useFetchBuiltinPipelines: jest.fn(),
      },
      {
        get: (target, prop: string) =>
          prop in target
            ? (target as Record<string, unknown>)[prop]
            : jest.fn(() => ({})),
      },
    ),
);
jest.mock('@/hooks/use-compilation-template-group-request', () => ({
  useDeleteCompilationTemplateGroup: () => ({ deleteGroup: jest.fn() }),
  useCreateCompilationTemplateGroup: () => ({
    createGroup: jest.fn(),
    loading: false,
  }),
}));
jest.mock('@/hooks/logic-hooks', () => ({
  useGoToPreviousPageOnEmpty: jest.fn(),
}));
const mockNavigateToAgentTemplates = jest.fn();
const mockNavigateToCompilationEditor = jest.fn();
jest.mock('@/hooks/logic-hooks/navigate-hooks', () => ({
  useNavigatePage: () => ({
    navigateToAgent: jest.fn(),
    navigateToAgentTemplates: mockNavigateToAgentTemplates,
    navigateToCompilationEditor: mockNavigateToCompilationEditor,
    navigateToBuiltinPipeline: jest.fn(() => jest.fn()),
  }),
}));
jest.mock('@/layouts/components/app-sidebar/use-sidebar-collapse', () => ({
  useSidebarCollapse: () => ({ setCollapsed: jest.fn() }),
}));
// The global routes mock supplies path constants without loading the data
// router, which needs the `Request` global jsdom lacks.
jest.mock('@/pages/agents/hooks/use-create-agent', () => ({
  useCreateAgentOrPipeline: () => ({
    creatingVisible: false,
    hideCreatingModal: jest.fn(),
    showCreatingModal: jest.fn(),
    loading: false,
    handleCreateAgentOrPipeline: jest.fn(),
  }),
}));
jest.mock('@/pages/agents/hooks/use-select-filters', () => ({
  useSelectFilters: jest.fn(() => []),
}));
const mockHandleImportJson = jest.fn();
jest.mock('@/pages/agents/use-import-json', () => ({
  useHandleImportJsonFile: jest.fn(() => ({
    handleImportJson: mockHandleImportJson,
    fileUploadVisible: false,
    onFileUploadOk: jest.fn(),
    hideFileUploadModal: jest.fn(),
  })),
}));
jest.mock('@/pages/agents/use-rename-agent', () => ({
  useRenameAgent: () => ({
    agentRenameLoading: false,
    initialAgentName: '',
    onAgentRenameOk: jest.fn(),
    agentRenameVisible: false,
    hideAgentRenameModal: jest.fn(),
    showAgentRenameModal: jest.fn(),
  }),
}));

// eslint-disable-next-line @typescript-eslint/no-var-requires
const agentRequest = jest.requireMock('@/hooks/use-agent-request');
// eslint-disable-next-line @typescript-eslint/no-var-requires
const importJson = jest.requireMock('@/pages/agents/use-import-json');

const catalog = [
  {
    id: 'general',
    title: 'General',
    description: 'Default',
    filename: 'a.json',
  },
  { id: 'book', title: 'Book', description: 'Long doc', filename: 'b.json' },
];

let currentSearch = '';
function LocationProbe() {
  currentSearch = useLocation().search;
  return null;
}

function renderAgents(initialEntry = '/agents') {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <QueryClientProvider client={new QueryClient()}>
        <TooltipProvider>
          <Agents />
          <LocationProbe />
        </TooltipProvider>
      </QueryClientProvider>
    </MemoryRouter>,
  );
}

const defaultListPage = {
  data: [] as Array<Record<string, unknown>>,
  loading: false,
  pagination: { current: 1, pageSize: 10, total: 0 },
  setPagination: jest.fn(),
  searchString: '',
  setSearchString: jest.fn(),
  handleInputChange: jest.fn(),
  filterValue: undefined as Record<string, unknown> | undefined,
  setFilterValue: jest.fn(),
  handleFilterSubmit: jest.fn(),
  checkValue: jest.fn(),
  debouncedSearchString: '',
};

function setListPage(overrides: Partial<typeof defaultListPage> = {}) {
  agentRequest.useFetchAgentListByPage.mockReturnValue({
    ...defaultListPage,
    ...overrides,
  });
}

function setBuiltin(canvas = catalog, loading = false) {
  agentRequest.useFetchBuiltinPipelines.mockReturnValue({
    data: { canvas, total: canvas.length },
    loading,
  });
}

beforeEach(() => {
  jest.clearAllMocks();
  setBuiltin();
  setListPage();
  currentSearch = '';
});

describe('Agents tabs', () => {
  it('defaults to the Workflow tab and requests the agent canvas list', () => {
    renderAgents();
    expect(screen.getByRole('heading', { name: 'Studio' })).toBeInTheDocument();
    expect(agentRequest.useFetchAgentListByPage).toHaveBeenCalledWith(
      AgentCategory.AgentCanvas,
    );
  });

  it('renders icon tabs below Studio and beside the toolbar', () => {
    renderAgents();

    const heading = screen.getByRole('heading', { name: 'Studio' });
    const workflowTab = screen.getByText('Workflow');
    const pipelineTab = screen.getByText('Pipeline');
    const compilationTab = screen.getByText('Compilation');
    const toolbar = screen.getByRole('toolbar');

    expect(screen.getByText('Compilation')).toBeInTheDocument();
    expect(screen.getByText('Pipeline')).toBeInTheDocument();
    expect(heading.compareDocumentPosition(workflowTab)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
    expect(workflowTab.compareDocumentPosition(toolbar)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
    expect(compilationTab.compareDocumentPosition(pipelineTab)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
    expect(pipelineTab.compareDocumentPosition(workflowTab)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
    expect(workflowTab.closest('h1')?.parentElement).toBe(
      toolbar.parentElement,
    );

    for (const [label, iconClass] of [
      ['Compilation', 'lucide-shapes'],
      ['Pipeline', 'lucide-route'],
      ['Workflow', 'lucide-network'],
    ]) {
      expect(screen.getByText(label).querySelector('svg')).toHaveClass(
        iconClass,
      );
    }
  });

  it('switches the tab through the URL and resets the page', () => {
    renderAgents('/agents?page=3');
    fireEvent.click(screen.getByText('Pipeline'));

    expect(currentSearch).toContain(
      `canvas_category=${AgentCategory.DataflowCanvas}`,
    );
    expect(currentSearch).toContain('page=1');
    expect(agentRequest.useFetchAgentListByPage.mock.calls.at(-1)?.[0]).toBe(
      AgentCategory.DataflowCanvas,
    );
  });

  it('falls back to the Workflow tab for an unknown canvas_category', () => {
    renderAgents('/agents?canvas_category=bogus');
    expect(agentRequest.useFetchAgentListByPage).toHaveBeenCalledWith(
      AgentCategory.AgentCanvas,
    );
  });
});

describe('Agents create actions per tab', () => {
  // The + dropdown and the non-search empty state render the same action
  // list; the empty state exposes them as plain buttons, which jsdom can
  // click reliably (radix dropdowns require pointer-capture polyfills).
  it('shows all three actions on the Workflow tab', () => {
    setListPage({ data: [], debouncedSearchString: '' });
    renderAgents();
    expect(screen.getByText('Create from blank')).toBeInTheDocument();
    expect(screen.getByText('Create from template')).toBeInTheDocument();
    expect(screen.getByText('Import JSON file')).toBeInTheDocument();
    expect(screen.getByTestId('create-agent')).toBeInTheDocument();
  });

  it('shows blank creation and import on the Pipeline tab', () => {
    setListPage({ data: [], debouncedSearchString: '' });
    // An empty built-in catalog keeps the Pipeline tab on the empty card.
    setBuiltin([]);
    renderAgents(`/agents?canvas_category=${AgentCategory.DataflowCanvas}`);
    expect(screen.getByText('Create from blank')).toBeInTheDocument();
    expect(screen.queryByText('Create from template')).not.toBeInTheDocument();
    expect(screen.getByText('Import JSON file')).toBeInTheDocument();
  });

  it('shows the empty card on the Compilation tab when the caller owns no operator', () => {
    setListPage({ data: [], debouncedSearchString: '' });
    renderAgents(
      `/agents?canvas_category=${AgentListItemType.CompilationTemplateGroup}`,
    );
    expect(
      screen.getByText('No compilation operator created yet'),
    ).toBeInTheDocument();
    // The Compiler tab lists the caller's own compilation template groups only:
    // the memory compilers behind the memory pipelines are not operators here.
    expect(screen.getByTestId('agents-empty-create')).toBeInTheDocument();
  });

  it('navigates straight to the compilation editor from the + button (no dropdown)', () => {
    renderAgents(
      `/agents?canvas_category=${AgentListItemType.CompilationTemplateGroup}`,
    );
    fireEvent.click(screen.getByTestId('create-agent'));
    expect(mockNavigateToCompilationEditor).toHaveBeenCalledWith();
    expect(screen.queryByTestId('agent-create-menu')).toBeNull();
  });

  it('opens workflow templates from the Workflow tab', () => {
    setListPage({ data: [], debouncedSearchString: '' });
    renderAgents();
    fireEvent.click(screen.getByText('Create from template'));
    expect(mockNavigateToAgentTemplates).toHaveBeenCalledWith(
      AgentCategory.AgentCanvas,
    );
  });

  it('scopes JSON import to the active tab category', () => {
    renderAgents(`/agents?canvas_category=${AgentCategory.DataflowCanvas}`);
    expect(importJson.useHandleImportJsonFile).toHaveBeenCalledWith(
      AgentCategory.DataflowCanvas,
    );
  });

  it('scopes the filter popover data to the active tab category', () => {
    // eslint-disable-next-line @typescript-eslint/no-var-requires
    const selectFilters = jest.requireMock(
      '@/pages/agents/hooks/use-select-filters',
    );
    renderAgents(`/agents?canvas_category=${AgentCategory.DataflowCanvas}`);
    expect(selectFilters.useSelectFilters).toHaveBeenCalledWith(
      AgentCategory.DataflowCanvas,
    );
  });
});

describe('Agents empty-state (built-in pipeline regression)', () => {
  it('shows the search-empty card on a zero-match search in the Pipeline tab', () => {
    // The bug: builtinVisible (category eligibility) kept the empty
    // CardContainer mounted instead of the search-empty card.
    setListPage({
      data: [],
      debouncedSearchString: 'zzz-no-match',
    });
    renderAgents(`/agents?canvas_category=${AgentCategory.DataflowCanvas}`);

    expect(screen.getByTestId('agents-search-empty')).toBeInTheDocument();
    expect(
      screen.queryByTestId('builtin-pipeline-section'),
    ).not.toBeInTheDocument();
  });

  it('keeps the built-in section when the search matches a built-in pipeline', () => {
    setListPage({
      data: [],
      debouncedSearchString: 'general',
    });
    renderAgents(`/agents?canvas_category=${AgentCategory.DataflowCanvas}`);

    expect(screen.getByTestId('builtin-pipeline-section')).toBeInTheDocument();
    expect(screen.queryByTestId('agents-search-empty')).not.toBeInTheDocument();
  });

  it('shows the non-search empty card with the tab-scoped actions', () => {
    setListPage({ data: [], debouncedSearchString: '' });
    renderAgents();

    expect(screen.queryByTestId('agents-search-empty')).not.toBeInTheDocument();
    // Workflow tab: the empty card exposes all three create actions.
    expect(screen.getByTestId('agents-empty-create')).toBeInTheDocument();
    expect(screen.getByText('Create from template')).toBeInTheDocument();
    expect(screen.getByText('Import JSON file')).toBeInTheDocument();
  });

  it('shows the search-empty card on a zero-match search in the Compilation tab', () => {
    setListPage({ data: [], debouncedSearchString: 'zzz-no-match' });
    renderAgents(
      `/agents?canvas_category=${AgentListItemType.CompilationTemplateGroup}`,
    );

    expect(screen.getByTestId('agents-search-empty')).toHaveTextContent(
      'Compilation operator not found',
    );
    expect(
      screen.queryByTestId('builtin-pipeline-section'),
    ).not.toBeInTheDocument();
  });

  it('shows the search-empty card in the Workflow tab (built-ins not eligible)', () => {
    setListPage({
      data: [],
      debouncedSearchString: 'zzz-no-match',
    });
    renderAgents();

    expect(screen.getByTestId('agents-search-empty')).toBeInTheDocument();
    expect(
      screen.queryByTestId('builtin-pipeline-section'),
    ).not.toBeInTheDocument();
  });

  it('renders nothing while the user list is loading', () => {
    setListPage({ data: [], loading: true });
    renderAgents();

    expect(screen.queryByTestId('agents-search-empty')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agents-empty-create')).not.toBeInTheDocument();
  });

  it('renders the content branch with user items (and footer) without an empty card', () => {
    setListPage({
      data: [
        {
          id: 'user-1',
          title: 'My Agent',
          canvas_category: AgentCategory.AgentCanvas,
          type: 'agent',
        },
      ],
      debouncedSearchString: '',
    });
    renderAgents();

    // No empty state is shown when there is at least one user item.
    expect(screen.queryByTestId('agents-search-empty')).not.toBeInTheDocument();
    expect(screen.queryByTestId('agents-empty-create')).not.toBeInTheDocument();
    // The user card itself is rendered.
    expect(screen.getByText('My Agent')).toBeInTheDocument();
  });
});

describe('Compilation empty card translations', () => {
  it.each([
    [
      'fr',
      'Aucun opérateur de compilation créé pour le moment',
      'Aucun opérateur de compilation trouvé',
    ],
    [
      'de',
      'No compilation operator created yet',
      'Compilation operator not found',
    ],
  ])(
    'renders both messages with %s as the default language',
    async (lng, title, missing) => {
      const i18n = createInstance();
      await i18n.init({
        lng,
        fallbackLng: lng,
        resources: { en, fr, de: { translation: {} } },
      });
      const card = (isSearch: boolean) => (
        <I18nextProvider i18n={i18n}>
          <EmptyAppCard type={EmptyCardType.Compilation} isSearch={isSearch} />
        </I18nextProvider>
      );
      const { rerender } = render(card(false));
      expect(screen.getByText(title)).toBeInTheDocument();
      rerender(card(true));
      expect(screen.getByText(missing)).toBeInTheDocument();
    },
  );
});
