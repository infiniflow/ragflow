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
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { PipelineView } from './pipeline-view';

const mockCopy = jest.fn();
const GeneralPipeline = {
  id: 'general',
  title: 'General',
  description: 'General pipeline',
};
let mockBuiltinPipelines = [GeneralPipeline];

jest.mock('@/hooks/use-agent-request', () => ({
  useFetchBuiltinPipelines: () => ({
    data: { canvas: mockBuiltinPipelines },
    loading: false,
  }),
}));

jest.mock(
  '@/components/agent-creation/hooks/use-copy-builtin-pipeline',
  () => ({
    useCopyBuiltinPipeline: () => ({ copy: mockCopy, copying: false }),
  }),
);

jest.mock('@/components/template-card', () => ({
  TemplateCard: ({ name, onUse }: { name: string; onUse: () => void }) => (
    <button onClick={onUse}>Use {name}</button>
  ),
}));

jest.mock('@/components/agent-creation/create-agent-dialog', () => ({
  CreateAgentDialog: ({
    onOk,
    selectedType,
  }: {
    onOk: (payload: { name: string }) => Promise<void>;
    selectedType: string;
  }) => (
    <div data-testid="pipeline-create-dialog">
      <span>{selectedType}</span>
      <button onClick={() => onOk({ name: 'Named pipeline' })}>Confirm</button>
    </div>
  ),
}));

describe('PipelineView', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockBuiltinPipelines = [GeneralPipeline];
  });

  it('renders the complete builtin pipeline catalog', () => {
    mockBuiltinPipelines = [
      'General',
      'Q&A',
      'Manual',
      'Table',
      'Paper',
      'Book',
    ].map((title) => ({
      ...GeneralPipeline,
      id: title.toLowerCase(),
      title,
    }));
    render(<PipelineView />);

    expect(screen.getAllByRole('button', { name: /^Use / })).toHaveLength(6);
    expect(
      screen.getByRole('button', { name: 'Use Paper' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Use Book' }),
    ).toBeInTheDocument();
  });

  it('creates the selected builtin with the exact entered name and closes on success', async () => {
    mockCopy.mockResolvedValue({ code: 0 });
    render(<PipelineView />);

    fireEvent.click(screen.getByRole('button', { name: 'Use General' }));
    expect(screen.getByTestId('pipeline-create-dialog')).toHaveTextContent(
      'flow',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Confirm' }));

    await waitFor(() => {
      expect(mockCopy).toHaveBeenCalledWith({
        id: 'general',
        title: 'General',
        name: 'Named pipeline',
      });
      expect(screen.queryByTestId('pipeline-create-dialog')).toBeNull();
    });
  });

  it('keeps the dialog open when creation fails', async () => {
    mockCopy.mockResolvedValue(null);
    render(<PipelineView />);

    fireEvent.click(screen.getByRole('button', { name: 'Use General' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm' }));

    await waitFor(() => expect(mockCopy).toHaveBeenCalled());
    expect(screen.getByTestId('pipeline-create-dialog')).toBeInTheDocument();
  });
});
