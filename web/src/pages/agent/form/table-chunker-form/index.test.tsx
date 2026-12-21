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
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import TableChunkerForm from './index';

jest.mock('react-i18next', () => ({
  ...jest.requireActual('react-i18next'),
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('../../hooks/use-watch-form-change', () => ({
  useWatchFormChange: () => {},
}));

const OriginalResizeObserver = Object.getOwnPropertyDescriptor(
  globalThis,
  'ResizeObserver',
);

beforeAll(() => {
  Object.defineProperty(globalThis, 'ResizeObserver', {
    configurable: true,
    value: class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  });
});

afterAll(() => {
  if (OriginalResizeObserver) {
    Object.defineProperty(globalThis, 'ResizeObserver', OriginalResizeObserver);
  } else {
    Reflect.deleteProperty(globalThis, 'ResizeObserver');
  }
});

describe('TableChunkerForm', () => {
  it('defaults rows_per_chunk to 1 and include_header to true for legacy nodes with only outputs', () => {
    const onValuesChange = jest.fn();
    const legacyNode = {
      id: 'TableChunker:FastFoxesJump',
      data: {
        form: {
          outputs: {
            chunks: { type: 'Array<Object>', value: [] },
          },
        },
      },
    };

    const { container } = render(
      <TooltipProvider>
        <TableChunkerForm
          node={legacyNode as any}
          onValuesChange={onValuesChange}
          hideOutputs
        />
      </TooltipProvider>,
    );

    const input = screen.getByRole('spinbutton') as HTMLInputElement;
    expect(input.value).toBe('1');
    const toggle = screen.getByRole('switch', {
      name: 'flow.tableChunkerIncludeHeader',
    });
    expect(toggle).toHaveAttribute('aria-checked', 'true');
    expect(container.querySelector('style')).toBeNull();
    expect(onValuesChange).toHaveBeenCalledWith(
      expect.objectContaining({ rows_per_chunk: 1, include_header: true }),
    );
  });

  it('keeps the image strategy when editing the row count and header', async () => {
    const onValuesChange = jest.fn();
    const node = {
      id: 'TableChunker:FastFoxesJump',
      data: {
        form: {
          rows_per_chunk: 5,
          image_strategy: 'references',
          include_header: true,
        },
      },
    };

    render(
      <TooltipProvider>
        <TableChunkerForm
          node={node as any}
          onValuesChange={onValuesChange}
          hideOutputs
        />
      </TooltipProvider>,
    );

    const input = screen.getByRole('spinbutton') as HTMLInputElement;
    expect(input.value).toBe('5');
    expect(screen.getByRole('combobox')).toHaveTextContent(
      'knowledgeConfiguration.imageReferences',
    );

    fireEvent.change(input, { target: { value: '10' } });
    expect(onValuesChange).toHaveBeenLastCalledWith(
      expect.objectContaining({ rows_per_chunk: 10 }),
    );

    const toggle = screen.getByRole('switch', {
      name: 'flow.tableChunkerIncludeHeader',
    });
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-checked', 'false');
    await waitFor(() =>
      expect(onValuesChange).toHaveBeenLastCalledWith(
        expect.objectContaining({
          rows_per_chunk: 10,
          include_header: false,
          image_strategy: 'references',
        }),
      ),
    );
  });
});
