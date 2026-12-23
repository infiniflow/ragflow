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
import { createRef, forwardRef } from 'react';
import { ModelReferenceSelect } from '../index';

const mockDirectSelectProps = jest.fn();

const FakeDirectSelect = forwardRef<
  HTMLButtonElement,
  import('@/components/model-tree-select').ModelTreeSelectProps
>(function FakeDirectSelect(props, ref) {
  mockDirectSelectProps(props);
  const handleClick = () => props.onChange?.('next-model');
  return (
    <button
      ref={ref}
      type="button"
      data-testid="direct-select"
      onClick={handleClick}
    >
      {props.value}
    </button>
  );
});

describe('OSS ModelReferenceSelect', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('renders only the direct selector and preserves its value and events', () => {
    const onChange = jest.fn();
    const ref = createRef<HTMLButtonElement>();
    render(
      <ModelReferenceSelect
        ref={ref}
        directModelSelect={FakeDirectSelect}
        value="model-1"
        onChange={onChange}
        placeholder="Pick a model"
        allowClear
      />,
    );

    const direct = screen.getByTestId('direct-select');
    expect(direct).toHaveTextContent('model-1');
    expect(ref.current).toBe(direct);
    expect(screen.queryByRole('radio')).not.toBeInTheDocument();
    expect(mockDirectSelectProps).toHaveBeenCalledTimes(1);
    expect(mockDirectSelectProps.mock.lastCall?.[0]).toMatchObject({
      value: 'model-1',
      placeholder: 'Pick a model',
      allowClear: true,
    });
    expect(mockDirectSelectProps.mock.lastCall?.[0]).not.toHaveProperty(
      'directModelSelect',
    );

    fireEvent.click(direct);
    expect(onChange).toHaveBeenCalledWith('next-model');
  });
});
