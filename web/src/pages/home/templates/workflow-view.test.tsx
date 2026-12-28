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

import { render, screen } from '@testing-library/react';
import { WorkflowView } from './workflow-view';

const WorkflowTitles = [
  'Deep research',
  'Dataset chatbot',
  'SEO writer',
  'Trip planner',
  'Web search',
  'Data expert',
];
const mockAgentTemplates = [
  ...WorkflowTitles.map((title, index) => ({
    id: `workflow-${index}`,
    title: { en: title, zh: title, de: title },
    description: { en: `${title} description`, zh: '', de: '' },
    avatar: '',
    canvas_category: 'agent_canvas',
  })),
  {
    id: 'pipeline-template',
    title: { en: 'Pipeline template', zh: '', de: '' },
    description: { en: '', zh: '', de: '' },
    avatar: '',
    canvas_category: 'dataflow_canvas',
  },
];

jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => key,
    i18n: { language: 'en' },
  }),
}));

const mockUseFetchAgentTemplates = jest.fn();

jest.mock('@/hooks/use-agent-request', () => ({
  useFetchAgentTemplates: () => mockUseFetchAgentTemplates(),
}));

jest.mock('@/components/ui/skeleton', () => ({
  CardSkeleton: () => <div data-testid="card-skeleton" />,
}));

jest.mock(
  '@/components/agent-creation/hooks/use-workflow-template-creator',
  () => ({
    useWorkflowTemplateCreator: () => ({
      creatingVisible: false,
      creatingLoading: false,
      selectedTemplate: undefined,
      showCreateDialog: jest.fn(),
      hideCreatingModal: jest.fn(),
      handleCreate: jest.fn(),
    }),
  }),
);

jest.mock('@/components/agent-creation/create-agent-dialog', () => ({
  CreateAgentDialog: () => null,
}));

jest.mock('@/components/template-card', () => ({
  WorkflowTemplateCard: ({
    template,
  }: {
    template: (typeof mockAgentTemplates)[number];
  }) => <button>Use {template.title.en}</button>,
}));

beforeEach(() => {
  mockUseFetchAgentTemplates.mockReset();
  mockUseFetchAgentTemplates.mockReturnValue({
    data: mockAgentTemplates,
    loading: false,
  });
});

describe('WorkflowView', () => {
  it('renders every workflow template without including pipeline templates', () => {
    render(<WorkflowView />);

    expect(screen.getAllByRole('button', { name: /^Use / })).toHaveLength(6);
    expect(
      screen.getByRole('button', { name: 'Use Data expert' }),
    ).toBeInTheDocument();
    expect(screen.queryByText('Use Pipeline template')).toBeNull();
  });

  it('shows skeletons instead of the empty state while templates load', () => {
    mockUseFetchAgentTemplates.mockReturnValue({ data: [], loading: true });

    render(<WorkflowView />);

    expect(screen.getAllByTestId('card-skeleton')).not.toHaveLength(0);
    expect(screen.getByRole('status')).toHaveTextContent('home.loading');
    expect(screen.queryByText('home.noTemplates')).not.toBeInTheDocument();
  });
});
