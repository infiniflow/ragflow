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
import React from 'react';

// `ui/button` pulls in react-router, whose dev build touches `TextEncoder` at
// import time (absent in jsdom). We only need a passthrough `Link` here.
jest.mock('react-router', () => ({
  Link: ({ children }: { children?: unknown }) => children,
}));

import EditTag from '..';
import { TooltipProvider } from '../../ui/tooltip';

describe('EditTag Enter handling', () => {
  const setup = () => {
    const onChange = jest.fn();
    render(
      React.createElement(EditTag, {
        value: [],
        onChange,
        addButtonTestId: 'add-tag',
        inputTestId: 'tag-input',
      }),
    );
    fireEvent.click(screen.getByTestId('add-tag'));
    const input = screen.getByTestId('tag-input');
    fireEvent.change(input, { target: { value: 'foo' } });
    return { onChange, input };
  };

  it('does not confirm the tag on the Enter that ends an IME composition', () => {
    const { onChange, input } = setup();

    fireEvent.keyDown(input, { key: 'Enter', isComposing: true });

    expect(onChange).not.toHaveBeenCalled();
  });

  it('confirms the tag on a plain Enter press', () => {
    const { onChange, input } = setup();

    fireEvent.keyDown(input, { key: 'Enter' });

    expect(onChange).toHaveBeenCalledWith(['foo']);
  });
});

describe('EditTag batch normalization', () => {
  it('adds each new trimmed tag once while preserving input order', () => {
    const onChange = jest.fn();
    render(
      <TooltipProvider>
        <EditTag
          value={['existing']}
          onChange={onChange}
          addButtonTestId="add-tag"
          inputTestId="tag-input"
        />
      </TooltipProvider>,
    );
    fireEvent.click(screen.getByTestId('add-tag'));
    const input = screen.getByTestId('tag-input');
    fireEvent.change(input, {
      target: { value: ' alpha ; existing ; alpha ; beta ; beta ;; ' },
    });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onChange).toHaveBeenCalledWith(['existing', 'alpha', 'beta']);
  });
});
