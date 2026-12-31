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

import { act, fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { InputSelect } from '../input-select';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

const options = [
  { label: 'global', value: 'global' },
  { label: 'asia-northeast1 (Tokyo)', value: 'asia-northeast1' },
];

function Region({ onChange }: { onChange: (value: unknown) => void }) {
  const [value, setValue] = useState<any>('');
  return (
    <InputSelect
      options={options}
      value={value}
      onChange={(next: any) => {
        setValue(next);
        onChange(next);
      }}
    />
  );
}

describe('InputSelect', () => {
  beforeEach(() => jest.useFakeTimers());
  afterEach(() => jest.useRealTimers());

  it('keeps the clicked option instead of the typed text', () => {
    const onChange = jest.fn();
    render(<Region onChange={onChange} />);
    const input = screen.getByRole('textbox');
    act(() => input.focus());
    fireEvent.change(input, { target: { value: 'tokyo' } });

    // The browser moves focus away from the input unless mousedown is prevented.
    const option = screen.getByText('asia-northeast1 (Tokyo)');
    if (fireEvent.mouseDown(option)) act(() => input.blur());
    fireEvent.click(option);
    act(() => jest.advanceTimersByTime(200));

    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange).toHaveBeenLastCalledWith('asia-northeast1');
  });

  it('has the typed text when the next button is clicked', () => {
    const onChange = jest.fn();
    render(<Region onChange={onChange} />);
    const input = screen.getByRole('textbox');
    act(() => input.focus());
    fireEvent.change(input, { target: { value: 'europe-west4' } });
    act(() => input.blur());

    expect(onChange).toHaveBeenLastCalledWith('europe-west4');
    // The full list would cover the button before the click ends.
    expect(screen.queryByText('global')).toBeNull();
    act(() => jest.advanceTimersByTime(200));
    expect(onChange).toHaveBeenCalledTimes(1);
  });

  it('reopens the options on a click after picking one of several', () => {
    const { container } = render(
      <InputSelect
        multi
        options={options}
        value={['eu']}
        onChange={jest.fn()}
      />,
    );
    fireEvent.click(container.firstElementChild!);
    const input = screen.getByRole('textbox');
    act(() => input.focus());
    const option = screen.getByText('global');
    if (fireEvent.mouseDown(option)) act(() => input.blur());
    fireEvent.click(option);
    act(() => jest.advanceTimersByTime(200));
    expect(screen.queryByText('asia-northeast1 (Tokyo)')).toBeNull();

    fireEvent.click(screen.getByRole('textbox'));
    expect(screen.getByText('asia-northeast1 (Tokyo)')).toBeTruthy();
  });
});
