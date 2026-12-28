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

import { fireEvent, render, screen } from '@testing-library/react';
import useGraphStore from '../store';
import { CanvasIssue, CanvasIssueType } from '../utils/canvas-checklist';
import { CanvasChecklist } from './canvas-checklist';

// Radix Popover measures via ResizeObserver, which jsdom does not provide.
class ResizeObserverMock {
  observe() {}
  unobserve() {}
  disconnect() {}
}
(globalThis as Record<string, unknown>).ResizeObserver = ResizeObserverMock;

const issue: CanvasIssue = {
  nodeId: 'Message:m1',
  nodeName: 'Message',
  operatorLabel: 'Message',
  type: CanvasIssueType.MissingRequired,
  messageKey: 'flow.messageMsg',
};

describe('CanvasChecklist', () => {
  beforeEach(() => {
    useGraphStore.setState({ nodeFocusRequest: null });
  });

  it('renders nothing when there are no issues', () => {
    const { container } = render(<CanvasChecklist issues={[]} />);

    expect(container).toBeEmptyDOMElement();
  });

  it('posts a node focus request with the form opened for variable issues', () => {
    render(<CanvasChecklist issues={[issue]} />);

    fireEvent.click(screen.getByTestId('canvas-checklist'));
    fireEvent.click(screen.getByTestId('canvas-checklist-issue'));

    expect(useGraphStore.getState().nodeFocusRequest).toEqual({
      nodeId: 'Message:m1',
      toolId: undefined,
      openForm: true,
      nonce: expect.any(Number),
    });
  });

  it('only highlights the node for orphan issues', () => {
    render(
      <CanvasChecklist issues={[{ ...issue, type: CanvasIssueType.Orphan }]} />,
    );

    fireEvent.click(screen.getByTestId('canvas-checklist'));
    fireEvent.click(screen.getByTestId('canvas-checklist-issue'));

    expect(useGraphStore.getState().nodeFocusRequest).toEqual({
      nodeId: 'Message:m1',
      toolId: undefined,
      openForm: false,
      nonce: expect.any(Number),
    });
  });

  it('groups issues from different tools of the same agent separately', () => {
    const toolIssue = (toolId: string, nodeName: string): CanvasIssue => ({
      nodeId: 'Tool:t1',
      toolId,
      nodeName,
      operatorLabel: 'Retrieval',
      type: CanvasIssueType.MissingRequired,
      messageKey: 'flow.retrievalDatasetMissing',
    });
    render(
      <CanvasChecklist
        issues={[
          toolIssue('tool-1', 'Agent / DocsA'),
          toolIssue('tool-2', 'Agent / DocsB'),
        ]}
      />,
    );

    fireEvent.click(screen.getByTestId('canvas-checklist'));

    expect(screen.getByText('Agent / DocsA')).toBeInTheDocument();
    expect(screen.getByText('Agent / DocsB')).toBeInTheDocument();
  });
});
