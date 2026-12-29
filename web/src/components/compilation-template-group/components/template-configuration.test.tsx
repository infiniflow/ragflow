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

import { Form } from '@/components/ui/form';
import { TooltipProvider } from '@/components/ui/tooltip';
import { render, screen } from '@testing-library/react';
import { useForm } from 'react-hook-form';
import { TemplateConfiguration } from './template-configuration';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

// The switch is what this suite is about; the editor around it is not.
jest.mock('@/components/switch-form-field', () => ({
  SwitchFormField: ({ label }: { label: string }) => (
    <div data-testid="switch">{label}</div>
  ),
}));

jest.mock('@/components/originui/select-with-search', () => ({
  SelectWithSearch: () => <div data-testid="kind-select" />,
}));

function renderConfiguration(kind: string, config = {}) {
  const Harness = () => {
    const form = useForm({
      defaultValues: {
        name: 'group',
        description: '',
        templates: [
          {
            name: 'template',
            description: '',
            kind,
            config: { entity: { fields: [] }, ...config },
          },
        ],
      },
    });

    return (
      <Form {...(form as any)}>
        <TemplateConfiguration
          form={form as any}
          builtins={[
            {
              id: kind,
              kind,
              display_name: 'Builtin',
              description: '',
              config: {},
            } as any,
          ]}
          kindOptions={[{ label: 'knowledge_graph', value: 'knowledge_graph' }]}
          selectedTemplateIndex={0}
        />
      </Form>
    );
  };

  return render(
    <TooltipProvider>
      <Harness />
    </TooltipProvider>,
  );
}

describe('TemplateConfiguration rechunk option', () => {
  it('offers the rechunk switch to a document compilation kind', () => {
    renderConfiguration('knowledge_graph');

    expect(screen.getByTestId('switch')).toHaveTextContent(
      'knowledgeCompilation.rechunkInput',
    );
  });

  it.each(['memory_notes', 'memory_facts'])(
    'does not offer the rechunk switch to %s',
    (kind) => {
      renderConfiguration(kind);

      expect(screen.queryByTestId('switch')).toBeNull();
      expect(
        screen.queryByText('knowledgeCompilation.rechunkInput'),
      ).toBeNull();
    },
  );
});

describe('TemplateConfiguration page scope', () => {
  it('offers the page scope to a wiki in entity mode', () => {
    renderConfiguration('wiki', { mode: 'entity' });

    expect(
      screen.getByText('knowledgeCompilation.pageScope'),
    ).toBeInTheDocument();
  });

  it.each([
    ['wiki', 'topic'],
    ['knowledge_graph', 'entity'],
  ])('does not offer the page scope to %s in %s mode', (kind, mode) => {
    renderConfiguration(kind, { mode });

    expect(screen.queryByText('knowledgeCompilation.pageScope')).toBeNull();
  });
});
