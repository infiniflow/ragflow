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
import { fireEvent, render, screen } from '@testing-library/react';
import { useForm } from 'react-hook-form';
import { MemoryRouter, Route, Routes as RouterRoutes } from 'react-router';
import { CompilationTemplateGroupEditor } from '.';

const mockUseForm = jest.fn();
const mockSubmit = jest.fn();
const mockSuccess = jest.fn();
const mockCancel = jest.fn();
const mockKindOptions = [
  { label: 'Graph', value: 'knowledge_graph' },
  { label: 'Mind map', value: 'mind_map' },
  { label: 'Wiki', value: 'wiki' },
];
const mockBuiltins = [
  {
    id: 'knowledge_graph',
    kind: 'knowledge_graph',
    display_name: 'Graph',
    description: '',
    config: { global_rules: 'graph rules' },
  },
  {
    id: 'mind_map',
    kind: 'mind_map',
    display_name: 'Mind map',
    description: '',
    config: { global_rules: 'mind map rules' },
  },
  {
    id: 'wiki',
    kind: 'wiki',
    display_name: 'Wiki',
    description: '',
    config: { mode: 'entity' },
  },
];

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('./hooks/use-edit-next-compilation-template-group', () => ({
  useEditNextCompilationTemplateGroup: () => ({
    form: mockUseForm(),
    kindOptions: mockKindOptions,
    builtins: mockBuiltins,
    onSubmit: mockSubmit,
    isLoading: false,
  }),
}));

jest.mock('./components/blueprint-section', () => ({
  BlueprintSection: () => null,
}));

jest.mock('./components/template-configuration', () => ({
  TemplateConfiguration: ({
    selectedTemplateIndex,
    templateSelectionDisabled,
  }: {
    selectedTemplateIndex: number;
    templateSelectionDisabled?: boolean;
  }) => {
    const { register } = jest.requireActual('react-hook-form').useFormContext();

    return (
      <>
        <input
          aria-label="Template name"
          {...register(`templates.${selectedTemplateIndex}.name`)}
        />
        <span data-testid="selected-template-index">
          {selectedTemplateIndex}
        </span>
        <span data-testid="template-selection-disabled">
          {String(templateSelectionDisabled)}
        </span>
      </>
    );
  },
}));

jest.mock('@/components/json-edit', () => ({
  __esModule: true,
  default: ({ value }: { value: Record<string, unknown> }) => (
    <pre data-testid="json-editor">{JSON.stringify(value)}</pre>
  ),
}));

function renderEditor({
  sidebarCollapsed,
  onSidebarCollapse,
  returnTo,
  lockedTemplate,
  defaultTemplates,
}: {
  sidebarCollapsed?: boolean;
  onSidebarCollapse?: () => void;
  returnTo?: string;
  lockedTemplate?: {
    id: string;
    kind: string;
    display_name: string;
    description: string;
    config: { global_rules?: string };
  };
  defaultTemplates?: {
    name: string;
    description?: string;
    kind: string;
    config?: Record<string, unknown>;
  }[];
} = {}) {
  mockUseForm.mockImplementation(() =>
    useForm({
      defaultValues: {
        templates: defaultTemplates ?? [
          { name: '', description: '', kind: '', config: {} },
        ],
      },
    }),
  );
  return render(
    <MemoryRouter
      initialEntries={[
        {
          pathname: '/compilation-templates/edit-next',
          state: returnTo ? { listReturnTo: returnTo } : null,
        },
      ]}
    >
      <TooltipProvider>
        <RouterRoutes>
          <Route
            path="/compilation-templates/edit-next"
            element={
              <CompilationTemplateGroupEditor
                lockedTemplate={lockedTemplate}
                onSuccess={mockSuccess}
                onCancel={mockCancel}
                cancelText="common.back"
                sidebarCollapsed={sidebarCollapsed}
                onSidebarCollapse={onSidebarCollapse}
              />
            }
          />
          <Route path="/agents" element={<div>Agent list</div>} />
        </RouterRoutes>
      </TooltipProvider>
    </MemoryRouter>,
  );
}

describe('CompilationTemplateGroupEditor', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockUseForm.mockImplementation(() =>
      useForm({
        defaultValues: {
          templates: [{ name: '', description: '', kind: '', config: {} }],
        },
      }),
    );
  });

  it('switches between configuration and live JSON without losing form values', () => {
    renderEditor({ onSidebarCollapse: jest.fn() });

    const nameInput = screen.getByRole('textbox', { name: 'Template name' });
    expect(nameInput).toHaveValue('');
    expect(screen.getByRole('heading', { name: 'common.name' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'common.save' })).toBeVisible();

    fireEvent.change(nameInput, { target: { value: 'Updated name' } });
    fireEvent.click(screen.getByRole('button', { name: 'JSON' }));

    expect(screen.getByTestId('json-editor')).toHaveTextContent('Updated name');
    expect(screen.getByRole('button', { name: 'common.save' })).toBeVisible();
    for (const button of screen.getAllByRole('button', {
      name: 'common.back',
    })) {
      expect(button).toBeVisible();
    }
    expect(
      screen.queryByRole('textbox', { name: 'Template name' }),
    ).not.toBeInTheDocument();

    fireEvent.click(
      screen.getByRole('button', {
        name: 'knowledgeCompilation.configuration',
      }),
    );

    expect(screen.getByRole('textbox', { name: 'Template name' })).toHaveValue(
      'Updated name',
    );
    expect(screen.getByRole('heading', { name: 'Updated name' })).toBeVisible();
  });

  it('disables template selection only for a home-page locked template', () => {
    const { unmount } = renderEditor({
      lockedTemplate: {
        id: 'general',
        kind: 'general',
        display_name: 'General compilation',
        description: 'Compile documents',
        config: {},
      },
    });
    expect(screen.getByTestId('template-selection-disabled')).toHaveTextContent(
      'true',
    );

    unmount();
    renderEditor();
    expect(screen.getByTestId('template-selection-disabled')).toHaveTextContent(
      'false',
    );
  });

  it('returns to the originating compilation template list from the sidebar', () => {
    renderEditor({
      onSidebarCollapse: jest.fn(),
      returnTo: '/agents?canvas_category=compilation_template_group',
    });

    const backButton = screen.getAllByRole('button', {
      name: 'common.back',
    })[0];
    expect(backButton).toHaveAttribute('type', 'button');

    fireEvent.click(backButton);

    expect(screen.getByText('Agent list')).toBeInTheDocument();
    expect(mockCancel).not.toHaveBeenCalled();
    expect(mockSubmit).not.toHaveBeenCalled();
  });

  it('returns to the compilation template list without a recorded list location', () => {
    renderEditor({ onSidebarCollapse: jest.fn() });

    fireEvent.click(screen.getAllByRole('button', { name: 'common.back' })[0]);

    expect(screen.getByText('Agent list')).toBeInTheDocument();
    expect(mockCancel).not.toHaveBeenCalled();
  });

  it('forwards cancel from the shared footer', () => {
    renderEditor();

    fireEvent.click(screen.getByRole('button', { name: 'common.back' }));

    expect(mockCancel).toHaveBeenCalledTimes(1);
  });

  it('shows the page title and forwards secondary sidebar collapse', () => {
    const onSidebarCollapse = jest.fn();
    renderEditor({ onSidebarCollapse });

    const collapseButton = screen.getByRole('button', {
      name: 'sidebar.collapseSidebar',
    });
    expect(collapseButton).toHaveAttribute('type', 'button');

    fireEvent.click(collapseButton);

    expect(onSidebarCollapse).toHaveBeenCalledTimes(1);
    expect(mockSubmit).not.toHaveBeenCalled();
  });

  it('hides the secondary sidebar but keeps the active content when collapsed', () => {
    const onSidebarCollapse = jest.fn();
    renderEditor({ sidebarCollapsed: true, onSidebarCollapse });

    expect(
      screen.queryByRole('button', {
        name: 'knowledgeCompilation.configuration',
      }),
    ).not.toBeInTheDocument();
    expect(
      screen.getByRole('textbox', { name: 'Template name' }),
    ).toBeInTheDocument();
  });

  it('keeps the sidebar visible without a title or collapse button in dialogs', () => {
    renderEditor();

    expect(
      screen.getByRole('button', {
        name: 'knowledgeCompilation.configuration',
      }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'sidebar.collapseSidebar' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('heading', { name: 'common.name' }),
    ).not.toBeInTheDocument();
  });

  it('switches the configuration form between templates in the group', () => {
    renderEditor({
      defaultTemplates: [
        {
          name: 'Graph template',
          kind: 'knowledge_graph',
          config: {},
        },
        { name: 'Mind map template', kind: 'mind_map', config: {} },
      ],
    });

    expect(screen.getByRole('textbox', { name: 'Template name' })).toHaveValue(
      'Graph template',
    );
    expect(screen.getByTestId('selected-template-index')).toHaveTextContent(
      '0',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Mind map template' }));

    expect(screen.getByRole('textbox', { name: 'Template name' })).toHaveValue(
      'Mind map template',
    );
    expect(screen.getByTestId('selected-template-index')).toHaveTextContent(
      '1',
    );
  });

  it('adds the next unused kind and selects the new template', () => {
    renderEditor({
      defaultTemplates: [
        { name: 'Graph template', kind: 'knowledge_graph', config: {} },
      ],
    });

    fireEvent.click(screen.getByRole('button', { name: 'common.add' }));

    expect(screen.getByRole('button', { name: 'Mind map' })).toBeVisible();
    expect(screen.getByRole('textbox', { name: 'Template name' })).toHaveValue(
      'Mind map',
    );
    expect(screen.getByTestId('selected-template-index')).toHaveTextContent(
      '1',
    );
  });

  it('replaces an untouched blank template instead of leaving it behind', () => {
    renderEditor();

    fireEvent.click(screen.getByRole('button', { name: 'common.add' }));

    expect(screen.getAllByRole('button', { name: 'Graph' })).toHaveLength(1);
    expect(
      screen.queryByRole('button', { name: 'Mind map' }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Template name' })).toHaveValue(
      'Graph',
    );
  });

  it('removes the selected template when the group has more than one', () => {
    renderEditor({
      defaultTemplates: [
        { name: 'Graph template', kind: 'knowledge_graph', config: {} },
        { name: 'Mind map template', kind: 'mind_map', config: {} },
      ],
    });

    fireEvent.click(screen.getByRole('button', { name: 'Mind map template' }));
    fireEvent.click(screen.getByRole('button', { name: 'common.remove' }));

    expect(
      screen.queryByRole('button', { name: 'Mind map template' }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Template name' })).toHaveValue(
      'Graph template',
    );
  });

  it('does not offer wiki as an extra template beside another kind', () => {
    renderEditor({
      defaultTemplates: [
        { name: 'Graph template', kind: 'knowledge_graph', config: {} },
      ],
    });

    fireEvent.click(screen.getByRole('button', { name: 'common.add' }));

    expect(
      screen.queryByRole('button', { name: 'Wiki' }),
    ).not.toBeInTheDocument();
  });

  it('hides group template actions for a home-page locked template', () => {
    renderEditor({
      lockedTemplate: {
        id: 'general',
        kind: 'general',
        display_name: 'General compilation',
        description: 'Compile documents',
        config: {},
      },
    });

    expect(
      screen.queryByRole('button', { name: 'common.add' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'common.remove' }),
    ).not.toBeInTheDocument();
  });
});
