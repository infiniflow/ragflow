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

import '@/locales/config';
import { fireEvent, render, screen } from '@testing-library/react';
import { CompilationView } from './compilation-view';

const mockNavigateToCompilationEditor = jest.fn();
const GeneralTemplate = {
  id: 'general',
  kind: 'general',
  display_name: 'General compilation',
  description: 'Compile documents',
  config: { global_rules: 'Preserve meaning' },
};
let mockBuiltinTemplates = [GeneralTemplate];

jest.mock('@/hooks/use-compilation-template-request', () => ({
  useFetchBuiltinCompilationTemplates: () => ({
    data: mockBuiltinTemplates,
    loading: false,
  }),
}));

jest.mock('@/hooks/logic-hooks/navigate-hooks', () => ({
  useNavigatePage: () => ({
    navigateToCompilationEditor: mockNavigateToCompilationEditor,
  }),
}));

jest.mock('@/components/template-card', () => ({
  TemplateCard: ({ name, onUse }: { name: string; onUse: () => void }) => (
    <button onClick={onUse}>Use {name}</button>
  ),
}));

jest.mock('@/components/create-compilation-template-group-dialog', () => ({
  CreateCompilationTemplateGroupDialog: ({
    lockedTemplate,
    onCreated,
  }: {
    lockedTemplate: { kind: string };
    onCreated: (group: { id: string }) => void;
  }) => (
    <div data-testid="compilation-create-dialog">
      <span>{lockedTemplate.kind}</span>
      <button onClick={() => onCreated({ id: 'created-group' })}>Saved</button>
    </div>
  ),
}));

describe('CompilationView', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockBuiltinTemplates = [GeneralTemplate];
  });

  it('renders every builtin available in the editor template selector', () => {
    mockBuiltinTemplates = [
      'Graph',
      'Mindmap',
      'PageIndex',
      'Timeline',
      'Tree',
      'Wiki',
    ].map((name) => ({
      ...GeneralTemplate,
      id: name.toLowerCase(),
      kind: name.toLowerCase(),
      display_name: name,
    }));
    render(<CompilationView />);

    expect(screen.getAllByRole('button', { name: /^Use / })).toHaveLength(6);
    expect(
      screen.getByRole('button', { name: 'Use Tree' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Use Wiki' }),
    ).toBeInTheDocument();
  });

  it('locks the selected builtin and navigates to the created group editor', () => {
    render(<CompilationView />);

    fireEvent.click(
      screen.getByRole('button', { name: 'Use General compilation' }),
    );
    expect(screen.getByTestId('compilation-create-dialog')).toHaveTextContent(
      'general',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Saved' }));
    expect(mockNavigateToCompilationEditor).toHaveBeenCalledWith(
      'created-group',
    );
    expect(screen.queryByTestId('compilation-create-dialog')).toBeNull();
  });
});
