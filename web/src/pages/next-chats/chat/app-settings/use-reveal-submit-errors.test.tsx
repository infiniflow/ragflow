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
import { useRevealSubmitErrors } from './use-reveal-submit-errors';

const scrollIntoViewMock = jest.fn();

beforeAll(() => {
  Element.prototype.scrollIntoView = scrollIntoViewMock;
});

beforeEach(() => {
  scrollIntoViewMock.mockClear();
});

function Harness() {
  const {
    formContainerRef,
    handleInvalidSubmit,
    modelSettingOpen,
    advancedSettingOpen,
    naiveSettingOpen,
    agenticSettingOpen,
  } = useRevealSubmitErrors();

  return (
    <form ref={formContainerRef}>
      <span data-testid="model-open">{String(modelSettingOpen)}</span>
      <span data-testid="advanced-open">{String(advancedSettingOpen)}</span>
      <span data-testid="naive-open">{String(naiveSettingOpen)}</span>
      <span data-testid="agentic-open">{String(agenticSettingOpen)}</span>
      <button type="button" onClick={handleInvalidSubmit}>
        save
      </button>
      <p id="name-form-item-message">Name is required</p>
    </form>
  );
}

describe('useRevealSubmitErrors', () => {
  it('keeps all sections collapsed initially', () => {
    render(<Harness />);

    expect(screen.getByTestId('model-open')).toHaveTextContent('false');
    expect(screen.getByTestId('advanced-open')).toHaveTextContent('false');
    expect(screen.getByTestId('naive-open')).toHaveTextContent('false');
    expect(screen.getByTestId('agentic-open')).toHaveTextContent('false');
  });

  it('expands all sections and scrolls to the first error on invalid submit', () => {
    render(<Harness />);

    fireEvent.click(screen.getByText('save'));

    expect(screen.getByTestId('model-open')).toHaveTextContent('true');
    expect(screen.getByTestId('advanced-open')).toHaveTextContent('true');
    expect(screen.getByTestId('naive-open')).toHaveTextContent('true');
    expect(screen.getByTestId('agentic-open')).toHaveTextContent('true');
    expect(scrollIntoViewMock).toHaveBeenCalledTimes(1);
    expect(scrollIntoViewMock).toHaveBeenCalledWith({
      behavior: 'smooth',
      block: 'center',
    });
    expect(scrollIntoViewMock.mock.instances[0]).toBe(
      screen.getByText('Name is required'),
    );
  });

  it('scrolls again on every repeated invalid submit', () => {
    render(<Harness />);

    fireEvent.click(screen.getByText('save'));
    fireEvent.click(screen.getByText('save'));

    expect(scrollIntoViewMock).toHaveBeenCalledTimes(2);
  });
});
