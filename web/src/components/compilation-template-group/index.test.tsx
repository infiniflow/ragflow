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

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('./hooks/use-edit-next-compilation-template-group', () => ({
  useEditNextCompilationTemplateGroup: () => ({
    form: mockUseForm(),
    kindOptions: [],
    builtins: [],
    onSubmit: mockSubmit,
    isLoading: false,
  }),
}));

jest.mock('./components/blueprint-section', () => ({
  BlueprintSection: () => null,
}));

jest.mock('./components/template-configuration', () => ({
  TemplateConfiguration: ({
    templateSelectionDisabled,
    selectedTemplateIndex = 0,
  }: {
    templateSelectionDisabled?: boolean;
    selectedTemplateIndex?: number;
  }) => {
    const { register } = jest.requireActual('react-hook-form').useFormContext();

    return (
      <>
        <span data-testid="selected-template-index">
          {selectedTemplateIndex}
        </span>
        <input
          aria-label="Template name"
          {...register(`templates.${selectedTemplateIndex}.name`)}
        />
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
} = {}) {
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
    mockUseForm.mockImplementation(useForm);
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

  it('lets an existing multi-template group switch between its templates', () => {
    mockUseForm.mockImplementation(() =>
      useForm({
        defaultValues: {
          name: 'Multi template group',
          templates: [
            {
              id: 'template-graph',
              name: 'Graph template',
              description: '',
              kind: 'knowledge_graph',
              config: { kind: 'knowledge_graph' },
            },
            {
              id: 'template-mindmap',
              name: 'Mind map template',
              description: '',
              kind: 'mind_map',
              config: { kind: 'mind_map' },
            },
          ],
        },
      }),
    );

    renderEditor({ onSidebarCollapse: jest.fn() });

    expect(screen.getByRole('tab', { name: 'Graph template' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    expect(screen.getByRole('textbox', { name: 'Template name' })).toHaveValue(
      'Graph template',
    );

    fireEvent.mouseDown(screen.getByRole('tab', { name: 'Mind map template' }));

    expect(screen.getByTestId('selected-template-index')).toHaveTextContent(
      '1',
    );
    expect(screen.getByRole('textbox', { name: 'Template name' })).toHaveValue(
      'Mind map template',
    );
  });

  it('lets a group add and remove templates while keeping at least one', () => {
    mockUseForm.mockImplementation(() =>
      useForm({
        defaultValues: {
          name: 'Single template group',
          templates: [
            {
              id: 'template-graph',
              name: 'Graph template',
              description: '',
              kind: 'knowledge_graph',
              config: { kind: 'knowledge_graph' },
            },
          ],
        },
      }),
    );

    renderEditor({ onSidebarCollapse: jest.fn() });

    expect(screen.getAllByRole('tab')).toHaveLength(1);
    expect(
      screen.queryByRole('button', {
        name: 'knowledgeCompilation.removeTemplate',
      }),
    ).not.toBeInTheDocument();

    fireEvent.click(
      screen.getByRole('button', { name: 'knowledgeCompilation.addTemplate' }),
    );

    expect(screen.getAllByRole('tab')).toHaveLength(2);
    expect(screen.getByTestId('selected-template-index')).toHaveTextContent(
      '1',
    );

    fireEvent.click(
      screen.getByRole('button', {
        name: 'knowledgeCompilation.removeTemplate',
      }),
    );

    expect(screen.getAllByRole('tab')).toHaveLength(1);
    expect(screen.getByTestId('selected-template-index')).toHaveTextContent(
      '0',
    );
    expect(screen.getByRole('textbox', { name: 'Template name' })).toHaveValue(
      'Graph template',
    );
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
});
