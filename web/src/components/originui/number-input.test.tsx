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
import NumberInput from './number-input';

describe('NumberInput integer mode', () => {
  it('does not propagate a pasted fractional value', () => {
    const onChange = jest.fn();
    render(<NumberInput value={3} onChange={onChange} integer />);

    fireEvent.change(screen.getByRole('spinbutton'), {
      target: { value: '3.5' },
    });

    expect(onChange).not.toHaveBeenCalled();
  });

  it('propagates an integer value', () => {
    const onChange = jest.fn();
    render(<NumberInput value={3} onChange={onChange} integer />);

    fireEvent.change(screen.getByRole('spinbutton'), {
      target: { value: '4' },
    });

    expect(onChange).toHaveBeenCalledWith(4);
  });

  it('does not truncate large integers through exponent notation', () => {
    const onChange = jest.fn();
    render(<NumberInput value={3} onChange={onChange} integer />);

    const input = screen.getByRole('spinbutton');
    fireEvent.change(input, {
      target: { value: '2666666666666666666666666' },
    });

    expect(onChange).not.toHaveBeenCalled();

    fireEvent.blur(input);

    expect(onChange).toHaveBeenLastCalledWith(Number.MAX_SAFE_INTEGER);
    expect(input).toHaveValue(Number.MAX_SAFE_INTEGER);
  });

  it('does not truncate fractional values in exponent notation', () => {
    const onChange = jest.fn();
    render(<NumberInput value={1} onChange={onChange} />);

    fireEvent.change(screen.getByRole('spinbutton'), {
      target: { value: '1.23e-7' },
    });

    expect(onChange).toHaveBeenCalledWith(1.23e-7);
  });

  it('allows fractional values when integer mode is disabled', () => {
    const onChange = jest.fn();
    render(<NumberInput value={1} onChange={onChange} />);

    fireEvent.change(screen.getByRole('spinbutton'), {
      target: { value: '0.5' },
    });

    expect(onChange).toHaveBeenCalledWith(0.5);
  });
});
